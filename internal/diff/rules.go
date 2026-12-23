package diff

// Rule is one rule of Diff: when it applies, and what it then sends. The first
// letter of ID is its list. inspect/stages.json has the same rules for the
// reader, and TestRules compares the two.
type Rule struct{ ID, When, Then string }

// The rules of list c say what the client needs for one slot, and the rules of
// list x if it needs the full list. The first rule that fits applies. Each rule
// of list l can apply. List j says which values a changed row sends.
var (
	NoCopy       = &Rule{"c0", "The server has no copy to compare with", "send the full tree"}
	SlotEqual    = &Rule{"c3", "The two values are equal", "send nothing"}
	SlotLists    = &Rule{"c4", "The old value and the new value are lists", "use the list rules"}
	SlotHTML     = &Rule{"c5", "The HTML around the values changed", "send this part again"}
	SlotInside   = &Rule{"c6", "Both values are parts of the page with the same HTML", "compare each value in it"}
	SlotTextPart = &Rule{"c7", "A text became a part of the page", "send the part"}
	SlotValue    = &Rule{"c8", "None of these", "send the new value"}

	FullRowHTML  = &Rule{"x2", "The template of the rows changed, or the place of the key", "yes: row-statics-changed"}
	FullKeys     = &Rule{"x5", "Two rows have the same key", "yes: repeated-key"}
	FullPlaces   = &Rule{"x6", "New rows are in more than three locations", "yes: scattered-inserts"}
	FullInRow    = &Rule{"x8", "A list inside a row must be sent in full", "yes: update-not-expressible"}
	ListsChanges = &Rule{"x9", "None of these", "no: send only the changes"}

	RowsGone    = &Rule{"l1", "A row is gone", "send: remove the row"}
	RowsChanged = &Rule{"l2", "A row has different values", "send: update the row"}
	RowsNew     = &Rule{"l3", "A row is new", "send: add the row"}
	RowsOrder   = &Rule{"l4", "The rows that stay changed order", "send: the new order"}

	RowHash = &Rule{"j1", "The server copy has only a hash of the row", "send all values of the row, without a key that is one value"}
	RowFull = &Rule{"j2", "The server copy has the full row", "send only the values that changed"}
)

// Rules are the rules above, in the order in which the code tries them.
var Rules = []*Rule{
	NoCopy, SlotEqual, SlotLists, SlotHTML, SlotInside, SlotTextPart, SlotValue,
	FullRowHTML, FullKeys, FullPlaces, FullInRow, ListsChanges,
	RowsGone, RowsChanged, RowsNew, RowsOrder,
	RowHash, RowFull,
}
