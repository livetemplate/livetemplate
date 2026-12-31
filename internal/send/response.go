package send

// Wire is the number of the message format. The client gets it with testdata/wire.ts, and each
// side writes a warning when the other has another one. Raise it by hand when a message changes
// so that an older client or an older server cannot read it.
const Wire = 5

// Outside is what an update changes outside the live part of the page.
type Outside struct {
	Title *string // nil if it did not change
	Tags  Tags
}

// Tags has attributes by the name of the tag.
type Tags map[string]map[string]*string

// Cause is what an update says about the action of this browser that caused it.
// The zero value is a push.
type Cause struct {
	Reply   *ResponseMetadata // nil for an update that is no reply
	Answers uint64            // the number of the action, or 0
	Reset   []string          // the fields of [UpdateResponse.Reset]
	Push    *[]PushedEvent    // see [UpdateResponse.Push]. A pointer, because each update copies Cause
	Read    []string          // the fields of [UpdateResponse.Read], nil if the client did not ask
	Uploads bool              // see [UpdateResponse.Uploads]
	Order   uint64            // see [UpdateResponse.Order]
	Page    string            // see [UpdateResponse.Page]
	Place   uint64            // see [UpdateResponse.Place]
	Address string            // see [UpdateResponse.Address]
}

// UpdateResponse is the form of a message to the client. [Encode] writes its
// fields by hand, so a new field needs a line there too.
type UpdateResponse struct {
	Tree interface{}       `json:"tree"` // Opaque tree update (internal format)
	Meta *ResponseMetadata `json:"meta,omitempty"`
	// Title is the page's new <title> text, set only when a title built from
	// template actions renders differently from the last one this session
	// sent. The client assigns it to document.title.
	Title *string `json:"title,omitempty"`
	// Tags has the attributes of <html> and <body> that changed, for a tag that
	// holds a template action. nil removes an attribute. With a full tree, it has
	// all attributes of such a tag.
	Tags Tags `json:"tags,omitempty"`
	// Wire is [Wire] in each message with a full tree.
	Wire int `json:"wire,omitempty"`
	// Answers is the number that the client gave the action which caused the
	// update. It is in the reply, which has Meta, and in the later results of the
	// action, which have none. A push has no number.
	Answers uint64 `json:"answers,omitempty"`
	// Reset has the names or ids of fields that must show the value of the server
	// again, also if it did not change.
	Reset []string `json:"reset,omitempty"`
	// Push has the events of the action for the scripts of the page, in the order of the calls.
	// Each one goes out one time. Core never sends it again, also not with the full page.
	Push []PushedEvent `json:"push,omitempty"`
	// Read has the names of the fields whose value the app read in the action. Only
	// the reply to a message with Reads has it, also if the app read none. Without it,
	// the client cannot know if an app corrected the text to the value from before, or
	// if it does not use the field at all.
	Read []string `json:"read,omitempty"`
	// Uploads says that only the state of the uploads changed, and not the data of the
	// app. So each file input is for the same record as before, and keeps its file.
	Uploads bool `json:"uploads,omitempty"`
	// Order is the number of an answer over HTTP to a page without a WebSocket. Each answer has a
	// higher number than the ones before. The browser says in X-Lvt-Shows which one its page
	// shows, and changes start from this one.
	Order uint64 `json:"order,omitempty"`
	// Page is the name and the id of the page, "<name>.<id>". It is only in the first
	// message, and only if the browser gave a name. The browser sends it back when it
	// connects again and with each request over HTTP.
	Page string `json:"page,omitempty"`
	// Place is the number of this message on its WebSocket. It is only in a first message
	// with Page, and it is random. Each later message for the page counts one more, and
	// has no number. So the browser knows the place of an update that comes over HTTP.
	Place uint64 `json:"place,omitempty"`
	// Address is the new address of the page. The method opened the path of its own page, so this
	// update has the page as after a new load, and no page loads.
	Address string `json:"address,omitempty"`
	// Number is the number of the update, only with WithInspect. The client
	// sends it back with what it did.
	Number uint64 `json:"number,omitempty"`
}

// PushedEvent is an event of the DOM that the client fires on an element of the page.
type PushedEvent struct {
	To    string `json:"to"` // the id of the element
	Event string `json:"event"`
	Data  any    `json:"data,omitempty"` // the detail of the event
}

// Result takes the place of an update on the WebSocket if the answer to a request brings this
// update. The browser puts the update into this place.
type Result struct {
	Answers uint64           `json:"answers"` // the number of the action
	Meta    ResponseMetadata `json:"meta"`
	// Changes has the places in the tree that the update changes, for example "0.3". Messages
	// for other places need not wait for it. nil says that all later messages must wait.
	Changes *[]string `json:"changes,omitempty"`
}

// Pong answers a ping of the browser. session.PongMessage has the JSON of the usual one.
type Pong struct {
	Pong bool   `json:"pong"`          // always true
	N    uint64 `json:"n,omitempty"`   // the number of the action that the ping asks for
	Has  *bool  `json:"has,omitempty"` // only with N: core has this action
}

// ResponseMetadata contains information about the action that generated the update.
type ResponseMetadata struct {
	Success      bool              `json:"success"`
	Errors       map[string]string `json:"errors"`
	Action       string            `json:"action,omitempty"`       // only on action responses
	NoMethod     bool              `json:"noMethod,omitempty"`     // the action has no method and needs none, see ActionMessage.Dialog
	Capabilities []string          `json:"capabilities,omitempty"` // only on initial render
	// Attributes lists the lvt-* attribute names present in the template, sent
	// only on initial render so the client can warn about any the registry has
	// no handler for. Distinct from Capabilities by design: a capability is a
	// server feature the client changes behavior for (see dispatch.go), whereas
	// this is a template fact nothing branches on.
	Attributes []string `json:"attributes,omitempty"`
}
