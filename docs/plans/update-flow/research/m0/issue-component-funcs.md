# Issue draft: component template funcs do not reach the update program

File this in livetemplate/livetemplate on the day the advisory is public, not before. It names the fallback path.

## Title

The funcs of a component TemplateSet are not available to live updates

## Body

`WithComponentTemplates` adds each set's `Funcs` to the page template (`t.tmpl`) in `parseComponentTemplates`, but not to `t.funcs`. The update program is parsed with `t.funcs`. So a component template that calls one of its own funcs cannot build the update program. The page is then served by the HTML fallback. Each update is a full tree built from the rendered HTML, not a diff.

To see it, make a template with `WithComponentTemplates` and a set whose template calls a func from `set.Funcs`, then call `Clone` and `ExecuteUpdates`. The log has one `falling back` line that names the func.

Apps work around it by calling `tmpl.Funcs(...)` with the component funcs after `New`. tinkerdown does this in `internal/server/websocket.go`, with a comment that says why.

Fix: merge each set's `Funcs` into `t.funcs` in `parseComponentTemplates`, as `(*Template).Funcs` does. Add a test that builds an update for a component that uses its own func, with no `Funcs` call.

Found while working on v0.39.9. Present on v0.39.8.
