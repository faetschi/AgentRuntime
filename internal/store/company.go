package store

import (
	"cmp"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/faetschi/agentruntime/internal/keys"
)

// migrations are applied once each, in order, after schema. PRAGMA user_version counts them. Only ever append.
var migrations = []string{
	// 1: company login.
	`CREATE TABLE identities (
		issuer TEXT NOT NULL, subject TEXT NOT NULL,
		user TEXT NOT NULL UNIQUE REFERENCES users ON DELETE CASCADE, PRIMARY KEY (issuer, subject));
	CREATE TABLE refresh_tokens (
		session TEXT PRIMARY KEY REFERENCES sessions ON DELETE CASCADE,
		token BLOB NOT NULL, checked INTEGER NOT NULL);`,
	// 2: admin page.
	`ALTER TABLE users ADD COLUMN admin INTEGER NOT NULL DEFAULT 0;
	CREATE TABLE jobs (
		id INTEGER PRIMARY KEY, instance TEXT NOT NULL, action TEXT NOT NULL, actor TEXT NOT NULL,
		state TEXT NOT NULL, message TEXT NOT NULL, at TEXT NOT NULL);
	CREATE INDEX jobs_instance ON jobs (instance);`,
	// 3: the audit log is searched by what a line is about; run marks an instance being restarted (see Changing).
	`CREATE INDEX audit_target ON audit (target, action);
	ALTER TABLE instances ADD COLUMN run INTEGER NOT NULL DEFAULT 0;`,
	// 4: limited rights for users.
	`ALTER TABLE instances ADD COLUMN limited_users INTEGER NOT NULL DEFAULT 0;`,
	// 5: the run a restart is to end, so that trying it again never ends a later one.
	`ALTER TABLE jobs ADD COLUMN run TEXT NOT NULL DEFAULT '';`,
	// 6: which portal sessions were put out of an instance by a new role there, until they open it again.
	`CREATE TABLE role_changes (
		session TEXT NOT NULL REFERENCES sessions ON DELETE CASCADE, instance TEXT NOT NULL, user TEXT NOT NULL,
		PRIMARY KEY (session, instance), FOREIGN KEY (instance, user) REFERENCES members ON DELETE CASCADE);`,
}

func migrate(db *sql.DB) error {
	tx, err := db.Begin() // immediate, so edge and an admin command can't both migrate
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version >= len(migrations) {
		return nil
	}
	for _, m := range migrations[version:] {
		if _, err := tx.Exec(m); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, len(migrations))); err != nil {
		return err
	}
	return tx.Commit()
}

// Identity is a person as the company's identity provider describes them.
type Identity struct {
	Issuer, Subject string   // who it is, and the only things that do
	Names           []string // what the user name may be made from, best first
	Display         string
}

// CompanyLogin finds the user of an identity, or creates it, never joining it to an existing user. With personal,
// creating the user also creates their own instance. first reports that the user was created now.
func (s *Store) CompanyLogin(id Identity, personal bool) (u User, first bool, err error) {
	tx, err := s.db.Begin() // immediate: two first logins at once make one user and one instance
	if err != nil {
		return u, false, err
	}
	defer tx.Rollback()
	display := cleanDisplay(id.Display)
	u.Company = true
	err = tx.QueryRow(`SELECT u.id, u.name, u.display, u.disabled FROM identities i JOIN users u ON u.id = i.user
		WHERE i.issuer = ? AND i.subject = ?`, id.Issuer, id.Subject).Scan(&u.ID, &u.Name, &u.Display, &u.Disabled)
	switch {
	case err == nil:
		if display == "" || display == u.Display || u.Disabled {
			return u, false, nil
		}
		u.Display = display
		if _, err := tx.Exec(`UPDATE users SET display = ? WHERE id = ?`, display, u.ID); err != nil {
			return u, false, err
		}
		return u, false, tx.Commit()
	case !errors.Is(err, sql.ErrNoRows):
		return u, false, err
	}

	u.ID = "u_" + rand.Text()
	if u.Name, err = free(userNameFrom(id.Names), 64, func(name string) (bool, error) {
		return exists(tx, `SELECT 1 FROM users WHERE name = ?`, name)
	}); err != nil {
		return u, false, err
	}
	u.Display = cmp.Or(display, u.Name)
	// No password hash: a company user can't log in with a password.
	if _, err := tx.Exec(`INSERT INTO users (id, name, display, hash) VALUES (?, ?, ?, x'')`, u.ID, u.Name, u.Display); err != nil {
		return u, false, err
	}
	if _, err := tx.Exec(`INSERT INTO identities VALUES (?, ?, ?)`, id.Issuer, id.Subject, u.ID); err != nil {
		return u, false, err
	}
	if err := s.audit(tx, u.Name, "first company login", ""); err != nil {
		return u, false, err
	}
	if personal {
		if err := s.personalInstance(tx, u); err != nil {
			return u, false, err
		}
	}
	return u, true, tx.Commit()
}

func (s *Store) personalInstance(tx *sql.Tx, u User) error {
	// The random end keeps the ID clear of a team's name, and of data or an AI key assignment left from an earlier
	// instance, also when the database was lost and knows nothing of it.
	id := instanceIDFrom(u.Name) + "-" + strings.ToLower(rand.Text()[:6])
	if !keys.ValidInstanceID(id) {
		return fmt.Errorf("made an invalid instance ID %q", id)
	}
	if _, err := tx.Exec(`INSERT INTO instances (id, name) VALUES (?, ?)`, id, u.Display); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO members VALUES (?, ?, 1)`, id, u.ID); err != nil {
		return err
	}
	if err := s.audit(tx, "edge", "instance create", id); err != nil {
		return err
	}
	return s.audit(tx, "edge", "member add admin=true", id+" "+u.Name)
}

func exists(db interface{ QueryRow(string, ...any) *sql.Row }, query string, args ...any) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT count(*) FROM (`+query+`)`, args...).Scan(&n)
	return n > 0, err
}

// free is base, or base-2, base-3 and so on, whichever is first not taken and at most max long.
func free(base string, max int, taken func(string) (bool, error)) (string, error) {
	name := base
	for n := 2; ; n++ {
		used, err := taken(name)
		if err != nil || !used {
			return name, err
		}
		suffix := fmt.Sprintf("-%d", n)
		name = strings.TrimRight(base[:min(len(base), max-len(suffix))], "-") + suffix
	}
}

var fold = strings.NewReplacer(
	"ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", "æ", "ae", "œ", "oe", "ø", "o", "å", "a",
	"á", "a", "à", "a", "â", "a", "ã", "a", "ą", "a", "é", "e", "è", "e", "ê", "e", "ë", "e", "ę", "e", "ě", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i", "ó", "o", "ò", "o", "ô", "o", "õ", "o", "ő", "o",
	"ú", "u", "ù", "u", "û", "u", "ű", "u", "ů", "u", "ç", "c", "ć", "c", "č", "c", "ñ", "n", "ń", "n", "ň", "n",
	"ł", "l", "ř", "r", "ś", "s", "š", "s", "ş", "s", "ť", "t", "ý", "y", "ź", "z", "ż", "z", "ž", "z", "ğ", "g")

// userNameFrom makes the first usable candidate fit userName.
func userNameFrom(candidates []string) string {
	for _, c := range candidates {
		name := strings.Map(func(r rune) rune {
			switch {
			case r >= 'a' && r <= 'z', r >= '0' && r <= '9', strings.ContainsRune("._@+-", r):
				return r
			case unicode.IsSpace(r):
				return '.'
			}
			return -1
		}, fold.Replace(strings.ToLower(strings.TrimSpace(c))))
		name = strings.TrimLeft(name, "._@+-")
		if name = strings.TrimRight(name[:min(len(name), 64)], "._@+-"); name != "" {
			return name
		}
	}
	return "user"
}

// instanceIDFrom makes the start of a valid instance ID, up to 23 long, from the part of a user name before any @.
func instanceIDFrom(name string) string {
	name, _, _ = strings.Cut(name, "@")
	id := strings.Join(strings.FieldsFunc(name, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') }), "-")
	if id == "" {
		return "user"
	}
	if id[0] >= '0' && id[0] <= '9' {
		id = "u-" + id
	}
	return strings.TrimRight(id[:min(len(id), 23)], "-")
}

// maxName is how many characters a name people see may have.
const maxName = 80

// tidy keeps a name printable and on one line.
func tidy(s string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, s)), " ")
}

// cleanDisplay also cuts a name from the provider, whom nobody can ask for a shorter one.
func cleanDisplay(s string) string {
	s = tidy(s)
	if r := []rune(s); len(r) > maxName {
		s = strings.TrimSpace(string(r[:maxName]))
	}
	return s
}

// Refresh is a portal session that is due for a check with the provider.
type Refresh struct {
	Session    string // hashed, as stored
	User, Name string
	Token      []byte // sealed
}

// SetRefresh keeps the sealed refresh token of a new portal session.
func (s *Store) SetRefresh(portalToken string, sealed []byte) error {
	_, err := s.db.Exec(`INSERT INTO refresh_tokens VALUES (?, ?, ?)`, hashToken(portalToken), sealed, s.Now().UnixMilli())
	return err
}

// DueRefreshes are the live sessions not checked for every.
func (s *Store) DueRefreshes(every time.Duration) ([]Refresh, error) {
	now := s.Now()
	return query(s.db, func(r *sql.Rows, f *Refresh) error {
		return r.Scan(&f.Session, &f.User, &f.Name, &f.Token)
	}, `SELECT t.session, u.id, u.name, t.token FROM refresh_tokens t
		JOIN sessions s ON s.hash = t.session JOIN users u ON u.id = s.user
		WHERE t.checked <= ? AND s.expires > ? AND u.disabled = 0`, now.Add(-every).UnixMilli(), now.UnixMilli())
}

// Checked records that a session's check with the provider is being made now.
func (s *Store) Checked(session string) error {
	_, err := s.db.Exec(`UPDATE refresh_tokens SET checked = ? WHERE session = ?`, s.Now().UnixMilli(), session)
	return err
}

// SaveRefresh replaces the token of a session, if the session is still there.
func (s *Store) SaveRefresh(session string, sealed []byte) error {
	_, err := s.db.Exec(`UPDATE refresh_tokens SET token = ? WHERE session = ?`, sealed, session)
	return err
}

// EndSessionsByProvider ends every session of a user the provider no longer vouches for.
func (s *Store) EndSessionsByProvider(user, name string) error {
	if _, err := s.db.Exec(`DELETE FROM sessions WHERE user = ?`, user); err != nil {
		return err
	}
	return s.Audit("edge", "sessions ended by provider", name)
}

// EndStaleSessions ends the sessions that the login settings no longer allow: those of company users of another
// provider than issuer, which is "" without company login, and with localOff those of local users.
func (s *Store) EndStaleSessions(issuer string, localOff bool) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE user IN (SELECT user FROM identities WHERE issuer != ?)
		OR ? AND user NOT IN (SELECT user FROM identities)`, issuer, localOff)
	return err
}
