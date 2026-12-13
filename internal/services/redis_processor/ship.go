package redis_processor

import (
	"context"

	"github.com/weeb-vip/algolia-sync/internal/logger"
	"github.com/weeb-vip/algolia-sync/internal/services/algolia"
	"github.com/weeb-vip/algolia-sync/internal/services/pending"
	"go.uber.org/zap"
)

var fold = pending.Fold[QueuedItem]{
	ID:     func(i QueuedItem) string { return i.Data.Id },
	Action: func(i QueuedItem) string { return i.Action },
	WithTags: func(doc, tags QueuedItem) QueuedItem {
		doc.Data = doc.Data.WithTags(tags.Data)
		return doc
	},
}

// ShipResult counts what Ship queued and what it could not.
type ShipResult struct {
	Total     int
	Succeeded int
	Failed    int
}

// Ship folds a claimed batch, oldest first, to one operation per anime and
// queues each on svc. The caller flushes.
func Ship(ctx context.Context, svc algolia.AlgoliaService[AnimeDocument], items []QueuedItem) ShipResult {
	log := logger.FromCtx(ctx)

	ops := fold.Collapse(items)
	result := ShipResult{Total: len(ops)}

	for _, item := range ops {
		var err error
		switch item.Action {
		case CreateAction, UpdateAction:
			doc := item.Data.ToDocument()
			_, err = svc.AddToIndex(ctx, doc)
		case DeleteAction:
			// Previously a TODO that logged a warning and moved on, which is
			// why the index accumulated ~2,860 records whose anime no longer
			// exists -- every one of them a search result leading to a 404.
			err = svc.DeleteFromIndex(ctx, item.Data.Id)
		case TagsAction:
			err = svc.UpdateTags(ctx, item.Data.ToTagsUpdate())
		default:
			log.Warn("Unknown action type",
				zap.String("action", item.Action),
				zap.String("objectId", item.Data.Id))
			result.Failed++
			continue
		}

		if err != nil {
			log.Error("Failed to queue item for Algolia",
				zap.Error(err),
				zap.String("action", item.Action),
				zap.String("objectId", item.Data.Id))
			result.Failed++
			continue
		}
		result.Succeeded++
	}

	return result
}
