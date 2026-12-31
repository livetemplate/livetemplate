package twopeople_test

// tpWant has, for each row, what each column gives today, in the order of tpColumns:
//
//	1   a new login cookie over the old one
//	2   a plain handler removes the cookie, then the second login
//	3   an action removes the cookie and returns an empty state
//	4   an action calls ctx.EndSession and removes the cookie
//	5   the browser drops the cookie, then the second login
//	6   as 2, while an action of the first person runs (6E: as 4)
//	7   as 2 in one tab, and a second tab stays open (7E: as 4)
//	L   the second person first loads another LiveTemplate page
//	8   a page whose Mount calls ctx.EndSession and removes the cookie (86: with 6, 87: with 7)
//	n   the browser leaves before it loads the page after the sign-out
//
// A cell is "ok" or the marks of what goes wrong: S (the second person sees the word), R (an
// action of the first one still runs), C (the second one changes data of the first one) and H
// (the page with the word has no "Cache-Control: no-store"). X/Y gives Y for the login by an
// Authenticator. "?S" is a flaky cell: it passes or gives S.
//
// The reasons:
//
//	F1  Without an Authenticator, the session group is the cookie of core. So a new login of the
//	    app keeps the stored fields (rows a, b, i2, o).
//	F2  A second handler keeps its fields (row j).
//	F3  The cookie lvt-flash names no user (row d).
//	F4  The errors of a form wait for the next WebSocket (row i3).
//	F5  The own topic is the topic of the session group (row g1).
//	F6  A tab that stays open keeps the group, so its Async result syncs (row f).
//	F7  An open WebSocket keeps the cookies that it opened with (row k).
//	F8  Core sets no Cache-Control for a page (row i1).
//	F9  An Async that an action starts after the browser left can still run (row f).
//	F10 Without ctx.EndSession, core does not know that a page is of a different person (row p).
//	    Its tab can send what the first person typed.
var tpWant = map[string]string{
	// F1
	"a-persist": "SC/ok ok SC/ok ok ok ok SC/ok ok SC/ok ok SC/ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok",
	// F1
	"b-persist-sync": "SC/ok ok SC/ok ok ok ok SC/ok ok SC/ok ok SC/ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok",
	"c-plain-field":  "ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok",
	// F3
	"d-flash":      "S S S S ok ok S S S/ok ok S/ok ok S ok ok ok ok ok ok ok ok ok ok ok ok",
	"e-form-error": "ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok",
	// F6, F9
	"f-async-result": "ok ok ok ok ok ok ok ok ?S ok S/ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok",
	// F5
	"g1-publish-own-topic":       "S/ok S/ok S/ok S/ok S/ok ok S/ok S/ok S/ok ok S/ok ok S/ok ok ok ok ok ok ok ok ok ok ok ok ok",
	"g2-publish-developer-topic": "ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok",
	"h-upload-and-file-name":     "ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok",
	// F8, F1
	"i1-headers-of-the-page": "SH/H H SH/H H H H SH/H H SH/H H SH/H H H H H H H H H H H H H H H",
	// F1
	"i2-back-and-reload": "SC/ok ok SC/ok ok ok ok SC/ok ok SC/ok ok SC/ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok",
	// F4
	"i3-back-before-any-load": "S/ok S/ok S/ok S/ok ok ok S/ok S/ok S/ok ok S/ok ok S/ok ok ok ok ok ok ok ok ok ok ok ok ok",
	// F2
	"j-second-handler": "SC/ok SC/ok SC/ok SC/ok SC/ok ok SC/ok SC/ok SC/ok ok SC/ok ok SC/ok ok ok ok ok ok ok ok ok ok ok ok ok",
	// F7
	"k-open-websocket":    "SRC/ok RC/ok SRC/ok RC/ok RC/ok ok SRC/ok RC/ok SRC/ok ok SRC/ok ok RC/ok ok ok ok ok ok ok ok ok ok ok ok ok",
	"l-changed-and-reads": "ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok",
	"m-outbox-waits":      "ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok",
	"n-async-of-mount":    "ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok",
	// F10
	"p-tab-that-slept": "S/ok S/ok S/ok S/ok S/ok ok S/ok S/ok S/ok ok S/ok ok S/ok ok ok ok ok ok ok ok ok ok ok ok ok",
	// F1
	"q-body-on-its-way": "S/ok S/ok S/ok S/ok S/ok ok S/ok S/ok S/ok ok S/ok ok S/ok ok ok ok ok ok ok ok ok ok ok ok ok",
	// F1
	"r-address-of-an-upload": "S/ok S/ok S/ok S/ok S/ok ok S/ok S/ok S/ok ok S/ok ok S/ok ok ok ok ok ok ok ok ok ok ok ok ok",
	// F1
	"o-inspector": "SC/ok ok SC/ok ok ok ok SC/ok ok SC/ok ok SC/ok ok ok ok ok ok ok ok ok ok ok ok ok ok ok",
}
