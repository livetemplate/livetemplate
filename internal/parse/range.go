package parse

import (
	"fmt"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"sync"
	"text/template/parse"

	"github.com/livetemplate/livetemplate/internal/build"
)

// parallelIterateThreshold is the minimum collection length at which
// iterateSlice splits work across goroutines. Below this, the goroutine
// setup + sync overhead exceeds the per-item walk cost. The threshold was
// chosen empirically: at N=256 with 8 cores the parallel path matches the
// sequential one; above it parallel pulls ahead.
const parallelIterateThreshold = 256

// handleRange processes {{range}}...{{end}} constructs.
func handleRange(node *parse.RangeNode, eval *evaluator, data interface{}, varCtx *varContext, ctx *Context) (*TreeNode, error) {
	collection, err := extractCollection(node, eval, data, varCtx)
	if err != nil {
		return nil, err
	}

	collectionValue := reflect.ValueOf(collection)
	if isEmpty(collectionValue) {
		return handleEmptyRange(node, eval, data, varCtx, ctx)
	}

	kind := collectionValue.Kind()
	if kind != reflect.Slice && kind != reflect.Array && kind != reflect.Map {
		return nil, &ParseError{
			Phase: "eval", NodeType: "range",
			Msg: fmt.Sprintf("range over non-iterable type: %v", kind),
		}
	}

	hasVarDecls := len(node.Pipe.Decl) > 0

	if kind == reflect.Map {
		return iterateMap(node, collectionValue, eval, data, varCtx, hasVarDecls, ctx)
	}
	return iterateSlice(node, collectionValue, eval, data, varCtx, hasVarDecls, ctx)
}

// extractCollection extracts the collection expression from a range node.
func extractCollection(node *parse.RangeNode, eval *evaluator, data interface{}, varCtx *varContext) (interface{}, error) {
	d := dot(data, varCtx)
	// Evaluate the pipe to get the collection
	val, err := eval.evalPipe(node.Pipe, d, varCtx)
	if err != nil {
		return nil, &ParseError{
			Phase: "eval", NodeType: "range",
			Expr: formatPipe(node.Pipe),
			Err:  err,
		}
	}
	return val, nil
}

// isEmpty checks if a collection value is nil or empty.
func isEmpty(v reflect.Value) bool {
	return !v.IsValid() ||
		(v.Kind() == reflect.Slice && v.Len() == 0) ||
		(v.Kind() == reflect.Array && v.Len() == 0) ||
		(v.Kind() == reflect.Map && v.Len() == 0)
}

// handleEmptyRange handles empty collections or else branches. The {{else}} goes
// through walkBranch, so like the list it stands in for it is one slot: merged into
// the surroundings, its tags stayed around the first item the list got.
func handleEmptyRange(node *parse.RangeNode, eval *evaluator, data interface{}, varCtx *varContext, ctx *Context) (*TreeNode, error) {
	if node.ElseList != nil {
		return walkBranch(node.ElseList, eval, data, varCtx, ctx)
	}
	emptyRange := NewTreeNode()
	if ctx.ShouldIncludeStatics() {
		emptyRange.Statics = defaultEmptyStatics
	}
	emptyRange.Range = NewRangeData([]interface{}{}, nil)
	return emptyRange, nil
}

// iterateSlice handles slice/array range iteration. Above
// parallelIterateThreshold items it dispatches to iterateSliceParallel,
// which splits per-item walkAST calls across runtime.NumCPU() workers.
// The walker, evaluator, parsed AST, and Context are all read-only after
// construction; each item gets its own varContext so no shared mutable
// state crosses goroutines.
func iterateSlice(node *parse.RangeNode, collection reflect.Value, eval *evaluator, data interface{}, parentVarCtx *varContext, hasVarDecls bool, ctx *Context) (*TreeNode, error) {
	n := collection.Len()
	if n >= parallelIterateThreshold && !assignsVars(node.List) {
		return iterateSliceParallel(node, collection, eval, data, parentVarCtx, hasVarDecls, ctx, n)
	}
	itemsWithStatics := make([]rangeItemWithStatics, 0, n)
	itemCtx := contextWithStatics(ctx)

	for i := 0; i < n; i++ {
		item := collection.Index(i).Interface()
		itemVarCtx := buildRangeItemVarCtx(node, i, item, data, parentVarCtx, hasVarDecls)

		itemTree, err := walkAST(node.List, eval, data, itemVarCtx, itemCtx)
		if err != nil {
			return nil, fmt.Errorf("range item %d error: %w", i, err)
		}

		itemsWithStatics = append(itemsWithStatics, rangeItemWithStatics{tree: itemTree})
	}
	return buildRangeTreeWithStatics(itemsWithStatics, ctx)
}

// iterateSliceParallel is the parallel implementation of iterateSlice.
// Each worker handles a contiguous chunk of the input collection and writes
// directly to its assigned slice indices, so result order matches input
// order without merge work. Reflect Index calls are pre-extracted into a
// flat []interface{} on the main goroutine to avoid concurrent reflect
// access on the same reflect.Value.
func iterateSliceParallel(node *parse.RangeNode, collection reflect.Value, eval *evaluator, data interface{}, parentVarCtx *varContext, hasVarDecls bool, ctx *Context, n int) (*TreeNode, error) {
	itemValues := make([]interface{}, n)
	for i := 0; i < n; i++ {
		itemValues[i] = collection.Index(i).Interface()
	}

	workers := runtime.NumCPU()
	if workers > n {
		workers = n
	}
	chunkSize := (n + workers - 1) / workers

	items := make([]rangeItemWithStatics, n)
	errs := make([]error, workers)
	itemCtx := contextWithStatics(ctx)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		start := w * chunkSize
		end := start + chunkSize
		if end > n {
			end = n
		}
		if start >= end {
			continue
		}
		wg.Add(1)
		go func(workerIdx, start, end int) {
			defer wg.Done()
			for i := start; i < end; i++ {
				itemVarCtx := buildRangeItemVarCtx(node, i, itemValues[i], data, parentVarCtx, hasVarDecls)
				itemTree, err := walkAST(node.List, eval, data, itemVarCtx, itemCtx)
				if err != nil {
					errs[workerIdx] = fmt.Errorf("range item %d error: %w", i, err)
					return
				}
				items[i] = rangeItemWithStatics{tree: itemTree}
			}
		}(w, start, end)
	}
	wg.Wait()

	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}

	return buildRangeTreeWithStatics(items, ctx)
}

// iterateMap handles map range iteration, in sorted key order as
// text/template does.
func iterateMap(node *parse.RangeNode, collection reflect.Value, eval *evaluator, data interface{}, parentVarCtx *varContext, hasVarDecls bool, ctx *Context) (*TreeNode, error) {
	keys := collection.MapKeys()
	sortMapKeys(keys)
	itemsWithStatics := make([]rangeItemWithStatics, 0, len(keys))
	itemCtx := contextWithStatics(ctx)

	for i, key := range keys {
		item := collection.MapIndex(key).Interface()
		itemVarCtx := buildRangeItemVarCtx(node, key.Interface(), item, data, parentVarCtx, hasVarDecls)

		itemTree, err := walkAST(node.List, eval, data, itemVarCtx, itemCtx)
		if err != nil {
			return nil, fmt.Errorf("range item %d error: %w", i, err)
		}

		itemsWithStatics = append(itemsWithStatics, rangeItemWithStatics{tree: itemTree})
	}
	return buildRangeTreeWithStatics(itemsWithStatics, ctx)
}

// sortMapKeys sorts map keys the way text/template's range does for the key
// kinds a template can use: numbers by value, strings and bools by their
// natural order. Keys of different kinds (in a map[interface{}]T) sort by
// reflect.Kind first, which text/template's own ordering doesn't promise to
// match, and keys of any other kind by their printed form. Either way the
// order is the same on every render.
func sortMapKeys(keys []reflect.Value) {
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.Kind() == reflect.Interface {
			a = a.Elem()
		}
		if b.Kind() == reflect.Interface {
			b = b.Elem()
		}
		if a.Kind() != b.Kind() {
			return a.Kind() < b.Kind()
		}
		switch a.Kind() {
		case reflect.String:
			return a.String() < b.String()
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			return a.Int() < b.Int()
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			return a.Uint() < b.Uint()
		case reflect.Float32, reflect.Float64:
			return a.Float() < b.Float()
		case reflect.Bool:
			return !a.Bool() && b.Bool()
		}
		return fmt.Sprint(a.Interface()) < fmt.Sprint(b.Interface())
	})
}

// buildRangeTreeWithStatics constructs the final range tree.
func buildRangeTreeWithStatics(items []rangeItemWithStatics, ctx *Context) (*TreeNode, error) {
	if len(items) == 0 {
		rangeTree := NewTreeNode()
		if ctx.ShouldIncludeStatics() {
			rangeTree.Statics = defaultEmptyStatics
		}
		rangeTree.Range = NewRangeData([]interface{}{}, nil)
		return rangeTree, nil
	}

	// walkList hands back a lone range child as the list itself, so an item
	// whose whole body is one range ({{range}}{{range}}…{{end}}{{end}}) is a
	// range tree with no dynamics, and extractItemDynamics would drop it (#554).
	// Give it a slot of its own, as a tag around the inner range would.
	itemCtx := contextWithStatics(ctx)
	for i := range items {
		if items[i].tree.HasRange() {
			items[i].tree = createWrapper(items[i].tree, itemCtx, WrapperNone)
		}
	}

	firstStatics := items[0].tree.Statics

	idKey := build.PositionKey(detectIDKey(firstStatics))

	if hasExplicitKeyAttribute(firstStatics) {
		if !keysByPosition(items) {
			// A composite value (data-key="row-{{.A}}-{{.B}}") is not one dynamic the
			// client can read by position, so key each item by the whole value (#547).
			// One composite value is enough: with {{if .ID}}{{.ID}}{{end}} the slot
			// of a row without an ID is a string, and a node in the other rows.
			if keys, ok := allItemKeys(items, wholeKey); ok {
				for i, item := range items {
					item.tree.AutoKey = keys[i]
				}
			} else {
				keyByHash(items)
			}
			idKey = "_k"
		}
	} else {
		// When every item is an invocation wrapper hiding a real <li data-key>
		// (the recursive {{template}} range shape), key by that data-key seen
		// through the wrapper. Stable per-item identity lets the diff engine
		// scope a deep edit to a nested ["u", key, …] instead of re-sending the
		// whole enclosing branch. Require ALL items to expose a key — mixing
		// stable keys with content hashes in one range breaks identity.
		// And require them to differ: the key inside can belong to something
		// the rows share, such as the author of two posts.
		if wrapperKeys, ok := allItemKeys(items, wrappedItemKey); ok && allDistinct(wrapperKeys) {
			for i, item := range items {
				item.tree.AutoKey = wrapperKeys[i]
			}
		} else {
			keyByHash(items)
		}
		idKey = "_k"
	}

	itemTrees := make([]interface{}, len(items))
	for i, item := range items {
		itemTrees[i] = extractItemDynamics(item.tree)
	}

	rangeTree := NewTreeNode()
	if ctx.ShouldIncludeStatics() {
		rangeTree.Statics = firstStatics
	}
	rangeTree.Range = NewRangeData(itemTrees, firstStatics)
	rangeTree.Metadata = NewTreeMetadata(idKey)
	return rangeTree, nil
}

// keyByHash keys each item by its content. Equal items hash the same, and
// repeated keys make every update resend the whole range. The second and later
// copies get "-2", "-3"…, which no 12-hex-digit hash contains; the first keeps
// its hash, so every key that didn't repeat is unchanged (#554).
func keyByHash(items []rangeItemWithStatics) {
	seen := make(map[string]int, len(items))
	for _, item := range items {
		key := generateItemHash(item.tree)
		n := seen[key] + 1
		seen[key] = n
		if n > 1 {
			key += "-" + strconv.Itoa(n)
		}
		item.tree.AutoKey = key
	}
}

// extractItemDynamics extracts only the dynamics from an item tree (no statics).
func extractItemDynamics(itemTree *TreeNode) *TreeNode {
	result := NewTreeNode()
	result.AutoKey = itemTree.AutoKey
	if len(itemTree.Dynamics) > 0 {
		result.Dynamics = make([]interface{}, len(itemTree.Dynamics))
		copy(result.Dynamics, itemTree.Dynamics)
	}
	return result
}
