package edge

import "net/http"

// Limiting the rights of an instance's users.

func (a *admin) limitedUsers() {
	id, ok := a.has()
	if !ok {
		return
	}
	on := a.r.PostFormValue("on")
	if on != "on" && on != "off" {
		a.instanceError(http.StatusBadRequest, "limited", "Choose on or off.")
		return
	}
	if err := a.db.SetLimitedUsers(id, on == "on"); err != nil {
		a.instanceError(http.StatusBadRequest, "limited", sentence(err))
		return
	}
	a.to("/admin/instances/"+id, "saved")
}
