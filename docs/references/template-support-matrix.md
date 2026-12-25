# What a template can use

A template can use everything that Go's `html/template` accepts. `html/template` renders the first page and each update, so a function, a loop or an escape works the same in both.

This page lists what is special in LiveTemplate: what an update sends for each construct, and which errors you can get.

## What an update sends

| Construct | Example | An update sends |
|---|---|---|
| A value | `{{.Name}}`, `{{printf "%d" .N}}`, `{{money .Total}}` | The new text, if it changed |
| `if`, `with`, `else` | `{{if .Done}}<b>done</b>{{end}}` | Only the changed values inside. If a different branch shows, the HTML of that branch |
| `range` | `{{range .Items}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}` | The rows that are new, changed, moved or gone |
| `break`, `continue` | `{{range .Items}}{{if .Hidden}}{{continue}}{{end}}<li>{{.Text}}</li>{{end}}` | The same as `range`. A `continue` at the start of a row leaves the row out |
| `define`, `template`, `block` | `{{template "row" .}}` | The same as if the template was written in that place |
| A template that calls itself | `{{define "node"}}{{range .Kids}}{{template "node" .}}{{end}}{{end}}` | Only the changes at the depth where they are |
| An action in the `<title>` | `<title>({{.Unread}}) Inbox</title>` | The new title, if its text changed |
| An action in the `<html>` or `<body>` tag | `<body class="{{if .Dark}}dark{{end}}">` | The attributes that changed. A class or an attribute that a script added stays |
| A call in an attribute or a script | `<a class="{{template "classes" .}}">` | The full text of the call, if it changed |

A `range` can read a slice, a map, a number, a channel or an iterator. A channel gives each value one time, so the next update does not show the old values. Use a slice for a list that stays. Do not use a number from a user, because `{{range .N}}` makes that many rows and has no limit.

Give each row a `data-key`. Without it, the key of a row is a hash of its values, and a changed row then counts as a new one. See [the specification](../specifications/tree-update-specification.md) for the messages.

## Functions and methods

| Construct | Example | Notes |
|---|---|---|
| A function of Go | `{{len .Items}}`, `{{index .Items 0}}` | All of them |
| Your own function | `{{money .Total}}` | Give it to `New` with `WithFuncs` |
| A method of the state | `{{.Total}}` | It runs one time in an update, also if the page reads it at many places |
| A method with arguments | `{{.Price "EUR"}}`, `{{$.Selected .ID}}` | It runs at each place |

A method can have a value or a pointer as its receiver. If it returns an error, the page load or the update stops.

`$` is the state, everywhere: in a loop, and in a template that you call with a different value. `.lvt` works in the same places.

## Names

A template reads the state by the names of Go. `{{.UserName}}` works, and the name in a `json` tag does not. `{{.}}` shows the full state, also a field with `json:"-"`. Name the fields that you want to show.

`Handle` compares the names in the template with the type of the state. If the state does not have a name, the app does not start:

```text
Handle: template "shop" does not fit its state:
shop.tmpl:4: {{.Totl}}: main.State has no field or method Totl
```

`Handle` cannot do this for a value in a map or in an `any`. `html/template` finds a wrong name there when it runs.

## HTML comments

LiveTemplate removes HTML comments, and the actions in them, as `html/template` does. The text stays in three places: inside an action (`{{"<!--"}}`), inside an attribute, and inside `<style>`, `<textarea>` or a string of a `<script>`.

A comment can hold a full block, such as `<!-- {{if .A}}x{{end}} -->`. If it holds only a part of a block, `New` returns an error.

## Errors

| Problem | When you see it |
|---|---|
| A syntax error, an unknown function, or a `{{template}}` with an unknown name | `New` returns an error with the file and the line |
| A computed name in `{{template}}` | `New`. Go does not have it. Use `{{if}}` around fixed names |
| A page that ends inside a tag, an attribute or a script. A `<script>` that starts with `<!--` counts too | `New` |
| A name that the state does not have | `Handle` panics |
| A nil pointer (`{{.User.Name}}` without a user), or an `index` out of range | When the page or the update runs. Put `{{with .User}}` around it |
| A template that calls itself more than 128 times | When the page or the update runs |

If a page load fails, the browser gets status 500. If an update fails, the server writes the error to the log and sends nothing. The browser then keeps the last correct page.

### Depth of a template that calls itself

The limit stops data that contains itself. If your data is deeper than 128, set a higher limit with `WithMaxTemplateDepth(256)` or with `LVT_MAX_TEMPLATE_DEPTH=256`.
