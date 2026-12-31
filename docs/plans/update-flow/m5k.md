# M5k: a new session at each sign-out

Alice signs out, and then Bob signs in at the same browser. After M5k, no page of Alice can show him something of her, or do something in his name. You approved it on 2026-12-30.

## Why a new rule

Before M5k, core gave each browser one name in a cookie, and the name stayed after a sign-out. Alice and Bob had the same name. So core had to clean each place that kept something of Alice: the saved fields, the messages, the files, the open tabs, and more.

A place that nobody thinks of stays, and each new feature brings a new place. More cleaning does not solve this.

## The one rule

**A page belongs to the last person that core made it for.** A session is one person at one browser, from one sign-in or sign-out to the next.

1. Each sign-out gives the browser a new random name. The old name never works again.
2. Each page carries a hash of the name of its session and a hash with its user. Nobody can read the name or the user in it.
3. Each time a page talks to the server, core asks if the person is the same. The same user keeps his page, also with a new name of the session. If a different person comes, the page loads again for him. If the login only ran out, the page stays and works without a user, until somebody signs in.

What core forgets to clean is then under a dead name, and Bob cannot reach it.

The tabs of one browser also tell each other that the session is a new one. Each tab then asks core who is there. Until the answer, it is hidden and sends nothing.

The saved fields still need cleaning, if an app chooses the groups of its visitors itself. Such a group can stay the same after a sign-out. [M5i](m5i.md) removes the saved fields, and then this cleaning goes away too.

## What a developer writes

An app that signs users in with `CookieAuthenticator` writes nothing. `SignIn` and `SignOut` do it.

An app with its own logout handler adds one line, the call of `EndSession`:

```go
func logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: "login", Path: "/", MaxAge: -1})
	livetemplate.EndSession(w, r)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
```

The app first deletes its login, and then it calls `EndSession`. The redirect goes to a page with the client, because this page tells the other tabs.

The call reaches all open tabs of this browser, on each page of the app. Phoenix LiveView needs two steps for the same: a new session, and a message to the open pages.

An own sign-in handler needs the same line, because core does not close the tabs of the guest there by itself. The tabs of a user who signs in again keep their text.

If a developer forgets the line, core writes one line into the log: "A cookie went away while a tab with it is open."

## What the user notices

| What the user does | What occurs |
|---|---|
| Signs out in one tab | The other tabs load again after about one second. Text that was not sent goes away |
| Signs out in the app, on the page with the button | This page loads again too |
| Signs in as a guest with open tabs | With `CookieAuthenticator`, the other tabs load again |
| Does nothing, and the login runs out | The open tabs stay, with the typed text. They work without a user |
| Signs in again, for example after the login ran out | His open tabs keep the page, the typed text and the cursor. They can be hidden for a moment |
| Opens five tabs at once in a new browser | All of them stay, and no text goes away |
| Signs out on the phone | The laptop stays signed in |
| Clicks, types, opens a page | No difference |

## What can break

- **An app that does not call `EndSession` in its own logout handler.** Core cannot see its sign-out. The log line helps, but only if a tab is open and the cookie goes away.
- **An app that gives each request a new user.** It loads its page one more time, and its clicks without a WebSocket do not work any more. The docs say that a user keeps one ID.
- **Two apps on one host.** They share the cookie. A sign-out in one app also ends the session in the other one. A user who is signed in there keeps his page. A guest there starts again, and loses his typed text and a cart that is only in fields of core. This is right, because a sign-out means that the person leaves this browser.
- **A guest with a cart who signs in.** His other tabs load again. The app must keep the cart in its database, under a cookie of its own.
- **An app that checks the login only in its own middleware.** Core then sees a guest on each page, and a new sign-in takes the text in the other tabs. Each handler behind a login needs an `Authenticator`.
- **Several people with one user ID.** Core sees one person, so a tab of the first one stays for the second one. The same occurs if two kinds of login at one address give the same ID to two people.
- **An app that serves its own copy of an old client.** An open tab does not load again. The new core needs the new client. Core names its own client, so other apps get the new one.
- **An app that chooses the groups itself and calls only `SignOut`.** If Alice and Bob get the same group, Bob sees the saved fields of the group. Core cannot know if the app wants to share them. The app must call `EndSession`.
- **A page of core in a shared cache.** It connects about one second later at each visit. A page of core does not belong into a shared cache.
- **An app whose database for logins does not answer.** The browser gets the status 503 in place of 401, because the user did nothing wrong.

## Decisions of the owner

| Question | Answer | The cost |
|---|---|---|
| Bob is a guest with a cart, and then he signs in. Does core end the session of the guest? | Yes. A person who used the browser before him then has no way into his account | His other open tabs load again |
| Alice signs out on her phone. Is she still signed in on her laptop? | Yes. `EndSession` is for this browser. For all her devices, the app calls `Close(UserTopic(id), reason)` | A developer must know both calls |
| An app has its own login and does not call `EndSession`. Does core write the log line also in production? | Yes, one line for each cookie name | A cookie that is no login can give this line one time |

[Details](details/m5k.md)
