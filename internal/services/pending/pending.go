// Package pending folds a claimed batch of queued index operations into at
// most one operation per record.
//
// The sync jobs used to replay a batch item by item, which was harmless while
// every item was a whole document and is wrong once some only carry tags. A
// tags update that follows a queued document has to land on top of it, and one
// that precedes it has to be overwritten by it; sending them as separate
// writes leaves the outcome to whichever Algolia applied last. Folding first
// makes the order explicit and also turns a burst of tag changes on one title
// -- a retag adds and removes several links, each its own event -- into one
// write.
package pending

const (
	createAction = "create"
	updateAction = "update"
	deleteAction = "delete"
	tagsAction   = "tags"
)

// Fold describes the queued item type to Collapse.
type Fold[T any] struct {
	ID     func(T) string
	Action func(T) string
	// WithTags returns doc carrying the tags from tags.
	WithTags func(doc, tags T) T
}

// Collapse reduces items, oldest first, to one per record. The result keeps
// the order in which each record first appeared.
//
// A later create, update or delete replaces whatever came before it: each is
// the whole truth about the record at that point. A later tags update is
// merged into a queued document, ignored after a delete (the record is gone),
// and replaces an earlier tags update.
//
// Items with an action this does not know are passed through untouched and
// never merged, so the sync job still sees and reports them.
func (f Fold[T]) Collapse(items []T) []T {
	out := make([]T, 0, len(items))
	at := make(map[string]int, len(items))

	for _, item := range items {
		action := f.Action(item)
		if !known(action) {
			out = append(out, item)
			continue
		}

		id := f.ID(item)
		i, seen := at[id]
		if !seen {
			at[id] = len(out)
			out = append(out, item)
			continue
		}

		if action != tagsAction {
			out[i] = item
			continue
		}

		switch f.Action(out[i]) {
		case createAction, updateAction:
			out[i] = f.WithTags(out[i], item)
		case deleteAction:
			// Deleted: a tag change on it has nothing to apply to.
		default:
			out[i] = item
		}
	}

	return out
}

func known(action string) bool {
	switch action {
	case createAction, updateAction, deleteAction, tagsAction:
		return true
	default:
		return false
	}
}
