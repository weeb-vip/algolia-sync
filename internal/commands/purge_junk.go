package commands

import (
	"context"

	"github.com/spf13/cobra"
	"github.com/weeb-vip/algolia-sync/config"
	"github.com/weeb-vip/algolia-sync/internal/logger"
	"github.com/weeb-vip/algolia-sync/internal/services/algolia"
	"github.com/weeb-vip/algolia-sync/internal/services/catalogue"
	"github.com/weeb-vip/algolia-sync/internal/services/junk_purge"
	"github.com/weeb-vip/algolia-sync/internal/services/redis_processor"
	"go.uber.org/zap"
)

var (
	purgeJunkApply       bool
	purgeJunkMaxDelete   int
	purgeJunkNoCatalogue bool
)

// purgeJunkCmd removes records that are not anime from the anime index.
//
// One-off cleanup for the anime_seasons rows anime-sync used to publish onto
// the anime search feed; see junk_purge for what counts as junk and why.
var purgeJunkCmd = &cobra.Command{
	Use:   "purge-junk",
	Short: "Remove index records that carry no anime fields (e.g. anime season rows)",
	Long: `Walks the Algolia index and finds records with none of title_en,
title_jp, title_romaji, slug or type -- the shape left by anime season rows
that were published onto the anime feed. Records whose id the catalogue knows
are reported and kept.

Reports without changing anything unless --apply is passed.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg := config.LoadConfigOrPanic()
		ctx := logger.WithCtx(context.Background(), logger.Get())
		log := logger.FromCtx(ctx)

		var live map[string]struct{}
		if !purgeJunkNoCatalogue {
			source := catalogue.New(cfg.SourceConfig.GraphQLHost)
			log.Info("reading catalogue", zap.String("endpoint", cfg.SourceConfig.GraphQLHost))
			entries, err := source.All(ctx)
			if err != nil {
				return err
			}
			live = make(map[string]struct{}, len(entries))
			for _, e := range entries {
				live[e.ID] = struct{}{}
			}
		}

		algoliaService := algolia.NewAlgoliaServiceWithoutTimer[redis_processor.AnimeDocument](ctx, cfg.AlgoliaConfig)
		flush := func(ctx context.Context) error {
			_, err := algoliaService.Flush(ctx)
			return err
		}

		res, err := junk_purge.Run(ctx, algoliaService, flush, junk_purge.Options{
			Apply:     purgeJunkApply,
			MaxDelete: purgeJunkMaxDelete,
			Live:      live,
		})
		if err != nil {
			return err
		}

		log.Info("purge-junk summary",
			zap.String("index", cfg.AlgoliaConfig.Index),
			zap.Int("scanned", res.Scanned),
			zap.Int("junk", len(res.Junk)),
			zap.Int("live_but_empty", len(res.LiveButEmpty)),
			zap.Int("deleted", res.Deleted))

		if len(res.LiveButEmpty) > 0 {
			log.Warn("records with no anime fields whose anime exists; kept, re-push them instead",
				zap.Strings("sample", sample(res.LiveButEmpty, 10)))
		}

		switch {
		case len(res.Junk) == 0:
			log.Info("nothing to remove")
		case res.RefusedOverLimit:
			log.Error("refusing to delete: more junk than the safety limit allows",
				zap.Int("junk", len(res.Junk)),
				zap.Int("limit", purgeJunkMaxDelete),
				zap.String("hint", "re-run with a higher --max-delete once the count is understood"))
		case !purgeJunkApply:
			log.Info("dry run; pass --apply to delete", zap.Strings("sample", sample(res.Junk, 10)))
		default:
			log.Info("removed junk records", zap.Int("count", res.Deleted))
		}
		return nil
	},
}

func sample(ids []string, n int) []string {
	if len(ids) > n {
		return ids[:n]
	}
	return ids
}

func init() {
	purgeJunkCmd.Flags().BoolVar(&purgeJunkApply, "apply", false,
		"actually delete the junk records (default is a dry run)")
	purgeJunkCmd.Flags().IntVar(&purgeJunkMaxDelete, "max-delete", 5000,
		"refuse to delete more than this many records in one run; 0 disables the check")
	purgeJunkCmd.Flags().BoolVar(&purgeJunkNoCatalogue, "no-catalogue", false,
		"skip the catalogue check that protects records whose anime exists")
	rootCmd.AddCommand(purgeJunkCmd)
}
