# BiblioBud style guide

How BiblioBud looks, behaves and talks. Read it before changing a page. It is
the current agreement, not law: if a rule is wrong, argue for a change and
update this page in the same PR.

Agreed with the maintainer on 2026-12-26. Parts of the app don't follow it yet;
see [Not built yet](#not-built-yet).

![The colours, buttons, a library row and the answer box, in light and dark](style-guide.svg)

## Who it is for

- **A few people in one household, for years.** Prefer speed over explanation,
  but a newcomer must manage without help.
- **The moment that matters most is in a shop:** one hand, a phone, poor signal,
  "do I have this?". When two needs conflict, this one wins.
- **At home, on a computer,** the same people tidy up, sort and compare.
  [Wide screens](#wide-screens) serve that, without a second version of the app.
- **It should feel** calm, useful and a little distinctive. Book covers bring the
  colour; the page around them stays quiet. No cream and brown "old bookshop"
  look, and no decoration that says nothing.

## Rules that hold everywhere

1. Every page works without JavaScript. Scripts only make it quicker.
2. One CSS file, the device's own font, no build step, no outside assets.
3. The Content-Security-Policy blocks `style=` attributes and inline scripts. Put
   styles in `app.css`.
4. Before adding something, try to remove or fold something.
5. Every page meets WCAG 2.2 AA ([how to check](#check-a-page)).

## Colour

Colours are CSS custom properties at the top of `internal/web/static/app.css`.
Never write a colour anywhere else, except in `favicon.svg`: it can't read them, so it
repeats `--accent`. Dark mode only gives the same names other
values, and it follows the device: there is no switch.

| Property | Light | Dark | Use for |
|---|---|---|---|
| `--bg` | `#f5f7fb` | `#10141d` | The page |
| `--surface` | `#ffffff` | `#1a202d` | Cards, fields, the bottom bar |
| `--text` | `#141b2d` | `#e6eaf3` | Text and rating stars |
| `--muted` | `#545f78` | `#a2adc4` | Authors, hints, facts |
| `--border` | `#d2d9e6` | `#333d52` | Lines that only separate. Never the edge of something you press or type in |
| `--control` | `#76819a` | `#75819c` | Edges of fields and outlined buttons |
| `--accent` | `#23479e` | `#8fb0ff` | Links, main buttons, what is selected |
| `--accent-hover` | `#1b377c` | `#abc4ff` | The same, under the pointer |
| `--accent-text` | `#ffffff` | `#0c1630` | Text on `--accent` |
| `--header` | `#1b2f6b` | `#17254f` | The top bar |
| `--header-text` | `#ffffff` | `#ffffff` | Text in the top bar |
| `--header-focus` | `#ffd84a` | `#ffd84a` | The focus ring in the top bar |
| `--owned` | `#ffd84a` | `#ffd84a` | **Only "you own this book"**, in any edition |
| `--owned-text` | `#2b2300` | `#2b2300` | Text on `--owned` |
| `--done` | `#1b6b45` | `#6fd0a0` | "Saved" and other good news |
| `--danger` | `#b3261e` | `#f2817a` | Errors, and buttons that delete |
| `--focus` | `#141b2d` | `#ffd84a` | The keyboard focus ring, except in the top bar |

- **Yellow means you own the book, in any edition, and nothing else,** apart from
  the thin focus ring. That is why it can be spotted at a glance. Rating stars are `--text`, so they don't compete.
- **Colour never carries a meaning alone.** "Owned" is also a word, an error is
  also a message, a chosen button also has `aria-pressed`.
- **Contrast:** at least 4.5 to 1 for text, and 3 to 1 for field edges, the focus
  ring and icons. The table meets this on `--bg` and `--surface`; the lowest are
  `--control` at 3.6 and `--muted` at 6.0. `--border` is only 1.3 to 1.7, which is
  why it may only separate. Measure again when you change a value.

## Type, spacing and size

- **Font:** `--font`, the device's own. No web fonts, and no serif titles: they
  look different on every device.
- **Sizes:** `h1` 1.6rem (2rem on wide screens), `h2` 1.3rem, `h3` 1.1rem, text
  1rem, small text 0.875rem. Nothing smaller. Fields are never under 1rem, because
  iPhones zoom the page in when you tap a smaller one.
- **Weight:** 400 for text, 600 for labels, buttons and book titles, 700 for
  headings and the logo.
- **Spacing:** only `--space-1` to `--space-5` (0.25, 0.5, 1, 1.5, 2.5rem). Within
  a group use 1 or 2, between fields 3, between sections 4 or 5.
- **Corners:** `--radius` (0.5rem) for fields, buttons and cards; fully round for
  badges and filters; 0.25rem for covers.
- **Touch targets:** at least 44 by 44 px (2.75rem) for anything you tap. AA only asks
  for 24; 44 suits one hand. A link inside a sentence is exempt. A link on its own
  line is not: pad it. The library's filters and table may go down to 32 px on
  wide screens with no touch input (`any-pointer: coarse` doesn't match).
- **Widths:** library and book pages 80rem, other pages 60rem, book form 32rem,
  account forms 26rem. Design at 390 px
  first. Nothing scrolls sideways at 320 px, which is also a 1280 px screen at 400%.
- **Movement:** none. If you ever add some, it stops under
  `prefers-reduced-motion`.

## Getting around

**Below 60rem wide** (phones, tablets, and desktops zoomed in)

- A bar at the bottom, by the thumb: **Library, Scan, Search**. Scan is the filled
  button.
- A top row with the logo and **Menu**, a `<details>` element, so it opens without
  JavaScript: Shelves, Tags, Add a book by hand, Settings, who is logged in, Log out.
- The bar must never hide what has focus: give the page the bar's height as
  `padding-bottom` and `scroll-padding-bottom`.
- Fix the bar in place only when the screen is at least 30rem high. Lower than
  that (zoomed in, or a phone held sideways) it would cover too much, so its links sit in
  the top row, or right under it when they don't fit. Not at the end of the page: Tab
  would jump there and back, and Scan would come after every book in the library.

**From 60rem** one row at the top: Library, Shelves, Tags, Scan, Settings, a search field,
and Menu for the rest (Add a book by hand, who is logged in, Log out). Everything at once
doesn't fit in 60rem. Links in the row have `--space-2` at the sides. Shelves, Tags and
Settings are in the HTML twice, in the row and in Menu, and CSS shows one of each. Search
is too: a link in the bar, a field in the row.

**On every width**

- The order in the HTML is logo, links, Menu, so that Tab follows the wide row.
- Menu pushes the page down when it opens. If it covered the page, it could hide what has
  focus, and closing it with Escape would need a script.
- The current page has `aria-current="page"` and is underlined. "Skip to content" stays the
  first link.
- Logged out, there is only the logo and "Log in".

## Wide screens

**Everything can be done on a phone and on a computer. A wide screen shows more of it
at once.** Never build something for one of them only: a computer zoomed to 200% gets the
phone layout, and nobody should lose a feature by zooming in.

From 60rem wide:

| Page | On a phone | On a wide screen |
|---|---|---|
| Library filters | Status open, shelf and tag folded | All open, in a column left of the list |
| Library list | Rows | A table: title and author, status, rating, owned, shelves, date added |
| Sorting | A drop-down above the list | The column headings, which are links |
| Several books at once | "Select books" shows the checkboxes | Checkboxes always there; the actions appear above the table once a book is ticked |
| Book page | One column | Cover and facts, then the answer and reading, then shelves, tags and copies, side by side |

- **One set of HTML, laid out twice by CSS.** Don't send a list and a table and hide one.
  The navigation is the only exception ([Getting around](#getting-around)).
  Three things need care:
  - *The table* is a `<table>` with explicit roles: `table`, `rowgroup`, `row`,
    `columnheader`, `cell`. Without them, `display: block` on a phone makes screen
    readers lose the rows.
  - *The row's link* is on the title. On a phone its `::after` covers the row, so all of
    it can be tapped; checkboxes sit above that.
  - *Folds that are open on wide screens* are a `<details>`, opened with
    `details::details-content { content-visibility: visible }`. Hide its `<summary>` only
    inside `@supports selector(::details-content)`, so older browsers keep a fold that
    works.
- **The order in the HTML is the phone's order,** except in the navigation. Columns must not make Tab jump around.
- **Tools for many books are quiet until needed.** Someone with one book to add should
  not have to look past them.

## What matters most on each page

The first item must be visible on a 390 by 844 px screen without scrolling.

| Page | First | Then |
|---|---|---|
| Library | Status filter and the books | Shelf and tag filters, folded in one `<details>` that is open while one is in use |
| Book | Cover, title, author, [the answer](#the-answer) | Reading, shelves and tags, copies, remove |
| Scan | Start camera | ISBN field, then "Add a book by hand" |
| Search | The search field | One list of results, saying which ones you own but not where they were found, then "Find more books" |
| Choose your edition | The editions, each with its cover and a "Choose this edition" button | More editions, back to the results |
| Shelves, Tags | Names with book counts, each a link | Rename and delete, folded |
| Forms | The first field | One main button at the end |
| Add a book, filled in by Open Library | Cover and [the answer](#the-answer) | The form |

## Books

- **In a list:** cover, title, author, then status, rating and owned. On a
  phone the whole row can be tapped; in the wide table only the title is a link. The same
  row in the library and in search.
- **One row per book, not per edition.** It shows the edition chosen for the library,
  and "Owned" if you have a copy of any edition. Search adds "3 editions" when there
  is more than one.
- **Naming an edition:** publisher and year, "Larkspur Press 1999". If neither is
  known, its ISBN.
- **Covers:** 48 by 72 px in lists, 88 by 132 on a phone's book page, 120 by 180 from
  40rem, 32 by 48 in the wide table. `alt=""`, because the title is right beside it.
- **No cover:** a tile with the title's first letter, `--muted` on `--surface` with a
  `--border` edge and `aria-hidden="true"`. An empty box looks like a broken image.
- **Titles** wrap and are never cut off. Facts go in one muted line: "Larkspur Press ·
  1999 · 197 pages". Leave out unknown facts, except the author: "No author listed".

### The answer

Every book page answers "do I have this?" in a box under the title, always in the
same place, however you got there. The page is about one edition, so the answer says
which edition you have. Use the first row that fits.

| When | Box | Buttons |
|---|---|---|
| You have a copy of this edition | **You own this** · "2 copies: hardcover, ebook", on `--owned` | |
| You have a copy of another edition | **You own another edition** · "Hardcover, Larkspur Press 1999", on `--owned` | I bought it |
| In your library, no copy | **You don't own this** · "It is in your library: Want to read" | I bought it |
| Not in your library, but [looks like](#likely-matches) a book you own | **You may own another edition** · "It looks like *Nine Winters at Harrow Sound*: hardcover, Larkspur Press 1999" | Same book; Different book: add it |
| Not in your library | **Not in your library** | Add to library |

- **Another edition is yellow,** because the question in a shop is "do I have this
  book?". The words say that the edition differs.
- **"May own" is not yellow.** Yellow is only for what is certain.
- **If you own this edition and others,** add a line: "Also: ebook, Dunmore House 2007".
- **"I bought it"** adds a copy of the edition on the page, with no details.
- **Buttons go under the box, never in it.** In dark mode the focus ring is the same
  yellow, so it would vanish.
- After a scan there is also "Scan another".

### Likely matches

An edition may belong to a book that is already here without being linked to it yet.
Missing that is how a book gets bought twice, so the last three rows above
also show its likely matches:

- **You own the match, and this edition is in your library without a copy:** keep "You
  don't own this" and add the line "You may own another edition", naming it.
- **The match is in your library, but you don't own it:** "This may already be in your
  library".
- **The match is only on this server:** "Not in your library", then "It may be another
  edition of a book on this server".
- **Several matches:** list up to five under the box, the ones you own first, each with
  its own "Same book". Then "Link another edition", then "Different book: add it": the
  question comes before its answers.
- **"Link another edition"** opens a search of this server for a book that the list
  doesn't have. It is on the page once: under the matches, or in Editions when there
  are none.

What the buttons do:

- **Same book** links the edition to that book. Show it only to someone who may do that.
  Leave it out for others and don't say why, because the reason can be that somebody else
  has the book. The only button is then "Add to library".
- If linking changes other people's libraries, which only the owner can do, "Same book"
  first opens a page that says how many people it affects.
- **Different book: add it** puts the edition in your library as a book of its own. To
  do neither, just leave the page; it asks again next time.

## Buttons and links

A **link** goes somewhere. A **button** changes something.

| Kind | Looks | Use for |
|---|---|---|
| Main (`button`) | Filled `--accent` | The one thing a form is for. One per form |
| Secondary (`.button-secondary`) | Outlined | Everything else: Edit, Filter, Add a copy |
| Danger (`.button-danger`) | Filled `--danger` | The final step of deleting, inside an opened fold. Nowhere else |
| Toggle (`aria-pressed`) | Outlined, filled when on | Status, shelves, tags, rating |

Don't grey out a button to stop a mistake. Let it be pressed and say what is wrong.

## Changing things

- **A tap saves at once; typing needs a Save button.** Status, shelves, tags and
  rating save when tapped. Dates and notes have Save, so half-typed text is
  never stored.
- **Rating** is a row of five stars, each a toggle named "1 star" to "5 stars", and
  "No rating". That doesn't cover half stars yet. Until the redesign
  ([#125](https://github.com/bibliobud/bibliobud/issues/125)) settles it, rating is a
  drop-down from "0.5 stars" to "5 stars", with Save.
- **Showing a rating:** five stars, to the nearest half, with "½" for a half: ★★★½☆. Many
  fonts lack a half-star character. Its name for screen readers has the number,
  with two decimals at most: "Rated 3.7 out of 5".
- **Things you rarely change are one line with Edit.** A copy reads "Hardcover,
  signed", then "Good · from 4 May 2025". When the book has several editions, the second
  line starts with the edition: "Larkspur Press 1999 · Good · from 4 May 2025". Edit
  opens its fields, in a `<details>`. Always-open fields make saved facts look like an
  unfinished form.
- **The times you read a book** are lines too, newest first: "3 May 2025 to 1 June 2025",
  "Started 3 May 2025", "Finished 1 June 2025" or "Dates not recorded". The line itself
  opens its two dates. One without a finish date is open while the status is "Reading".
  Call one "a time you read it" on the site, not "a reading". While the status is
  "Reading", the newest says that finishing also takes a tap on "Read".
- **Two Save buttons in one section say what they save:** "Save dates" in a time you
  read it, "Save rating and notes" below. With only "Save", people fill in both and
  press one.
- **Deleting takes two steps on the page.** The first opens a fold ("Remove from
  library…"), and pressing it again closes it. Inside, say everything that will be lost
  and that it can't be undone, then the red button. No browser pop-ups: they do nothing without JavaScript, and
  people click through them.

## Forms

- Every field has a visible label above it. A placeholder is not a label: it
  disappears when you type. The search field may hide its label.
- Mark the exception: "Email (optional)" when most fields are required, "Only the
  title is required" when most are not.
- A hint sits under its field and is linked with `aria-describedby`.
- An error sits under its field, in `--danger`, linked with `aria-describedby`, and
  the field has `aria-invalid="true"`. Keep everything that was typed, except
  passwords.
- When the page comes back with errors, the first wrong field has `autofocus`. That
  needs no JavaScript.

## Feedback

- **Say it where it happened,** beside the button that was pressed. `feedback.js` does
  this for every HTMX form, and tells screen readers.
- **"Saved" stays until something changes.** Nothing disappears on a timer.
- **After a new page loads,** use a `.notice` at the top, with `role="status"`, or
  `role="alert"` for a problem. Show it once, not again on reload.
- **Focus** stays on what was pressed. If that is gone, it moves to the section's
  heading.
- **Empty pages** say what would be here and offer the next step. A filter with no
  matches is not an empty library.

| Where | Write |
|---|---|
| Empty library | "Your library is empty. Scan a book, search for one, or import your list." |
| Filter with no matches | "No books match these filters. Clear the filters." |
| No shelves | "You have no shelves yet. A shelf is any group you like, such as Lent out." |

## Words

Plain and direct. Say what happened, what became of the person's work, and what to
do next, in that order. Leave out a part that doesn't apply.

> No answer from the server, so this may not have been saved. What you typed is
> still here. Check your connection and try again.

- **Leave out** "Oops", "Sorry", "please", exclamation marks, error codes and names
  from the code.
- **Only say what is known.** If it may have been saved, say "may".
- **Following a message must never do harm.** After adding something, don't say "Save
  again": that adds a second one. Say where to edit it.
- **Buttons are a verb, and the thing if it isn't obvious:** "Add shelf", "Change
  password". The same action has the same name everywhere, and the message echoes it:
  "Add copy", then "Copy added".
- **Sentence case** for headings, buttons and labels: "Add a book".
- **"You" and "your"** for the reader. Don't say "we"; the server is "this server".
- **American spelling** on the site, as in the README. Dates in text are "4 May 2025",
  which reads the same everywhere; date fields follow the browser.
- **People's own words** go in curly quotes: “Favorites”.

| Say | For | Not |
|---|---|---|
| Add | It ends up in your library, or on your shelf | Create, save. Never for a book that is only stored on the server |
| Join, separate | Make two books one, or give an edition a book of its own. Only the owner does this, for everyone. The button that starts a join is "Same book" | Merge, split, group |
| Remove | Take out of your library or off a shelf | Delete |
| Delete | It is gone: a copy, a shelf, a tag | Remove |
| Own, owned | You have at least one copy, of any edition | Have, in library |
| Copy | One thing you own | Item |
| Edition | One published version, with its own ISBN | Version |
| Look up | Find a book by its ISBN. Changes nothing | Add, fetch |
| Log in, log out | | Sign in, signed out |
| Sign up | Make an account | Register |
| Goodreads | | GoodReads |

## Check a page

Look at the page in each of these before opening a PR. Browser developer tools can do
all of it.

1. 390 px and 1280 px wide, light and dark. Anything you can do on one, you can do on
   the other.
2. Empty, full, with a very long title, and with every error showing.
3. 320 px wide: nothing scrolls sideways or is cut off.
4. Keyboard only: Tab reaches everything in reading order, the ring is always
   visible, and the bottom bar never covers it.
5. JavaScript off: everything still works, and deleting still takes two steps.
6. One `h1`, no skipped heading levels, a label on every field, and a name on every
   button that makes sense by itself ("Edit hardcover, Larkspur Press 1999", not "Edit"; the
   extra words can be `.visually-hidden`).
7. After a change, the result is in one of the live regions in `layout.html`.
8. New colours: measure the contrast. Any WCAG contrast checker works.

A screen reader and a real iPhone find things this list can't. Try them when a
change is large, and say in the PR what you didn't check.

## Not built yet

The larger things the app doesn't do yet, on 2026-12-26. Delete a line when it lands.

- The folded shelf and tag filter.
- Everything under [Wide screens](#wide-screens). Sorting and the table
  ([#100](https://github.com/bibliobud/bibliobud/issues/100)) and
  changing several books at once ([#101](https://github.com/bibliobud/bibliobud/issues/101))
  are features of their own.
- One-line copies, star buttons and letter tiles.
- Search results that say which books you own, in the same row as the library's.
- Book facts on one line, and the texts for empty pages.
- Sizes: covers and page widths.
- Notices shown once: they come back on reload.
- `autofocus` on the first error, and hints linked to their fields.
- The wording rules, across the site: [#79](https://github.com/bibliobud/bibliobud/issues/79).
