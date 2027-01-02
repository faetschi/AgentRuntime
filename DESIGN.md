# Design

The web pages (`internal/edge`): portal, admin pages, login. Server-rendered, one stylesheet, `style.css`.

## Theme

Its own, chosen by the owner: a control cabinet. Dark side bar, light grey housing, white panels, DIN lettering for
titles and numbers, lamps for what is on. Blue is for links and buttons. Any other colour is a state, and a state always
has a word. Light and dark.
Green means known to be well. What runs without anyone knowing how well has a filled grey lamp, what is stopped a hollow
one. A bar shows what is used, and so does the number beside it.

## Scales

They are the variables at the top of `style.css`. Use those and nothing in between.

- Distance: 4, 8, 12, 16, 20, 24, 32 px. Inside a group 4 to 8, between panels 16.
- Text: 13 (details), 15 (normal), 17 (panel title), 22 (numbers), 28 (page title, 22 on phones).
- Corners: 6 (chips), 8 (controls), 12 (panels, menus, questions).
- Controls are 36 px high, 44 on phones and touch screens.

## Layout

- Every page begins at the same place on the left. Title, search and action are one line.
- A table column is as wide as what is in it. What is left goes to a column that can use it: bars, or names side by side.
- Panels: one column below 1152 px (small ones in pairs), two above, three from 1600. Pages with two panels stay narrower.
- Look at 390, 768, 1024, 1440 and 1920 px, with a name of 80 characters, with many rows and with none.

## Main tasks

- A member opens their instance.
- An admin adds a person to a team, and gives the team a key.

## Words

Instance, person, member, AI key. Create and delete (things), add and remove (members), replace (a key), stop, open.

## Rejected by the owner

- Too much empty space: wide cards with little in them, large gaps between columns, loose rows.
- Long explanations on the page. They open at the (i).
- Separate edit buttons and forms. Names are edited in the title, choices save themselves.

## Gate

For the frontend-rails check, `--type app --audit --dark`.

```gate
# The focus ring is on the label around the title, not on the field in it.
ignore: B13 textarea
# Pages are rendered with their data. TestUI and TestInBrowser have the other states.
ignore: S01
# The head of a table, which phones only read out.
ignore: K02 th
# Pushed to the right edge with an automatic margin, which is no distance.
ignore: R12 details.info
ignore: R12 .bar-top
```
