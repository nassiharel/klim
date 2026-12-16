package envid

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/nassiharel/klim/internal/build"
	"github.com/nassiharel/klim/internal/config"
	"github.com/nassiharel/klim/internal/custompacks"
	"github.com/nassiharel/klim/internal/favorites"
	"github.com/nassiharel/klim/internal/registry"
	"github.com/nassiharel/klim/internal/service"
)

// BuildOptions controls Build. Zero value is valid for normal use.
type BuildOptions struct {
	// Now overrides the timestamp baked into Profile.GeneratedAt.
	// Tests set this; production callers leave it zero.
	Now time.Time
}

// Build assembles a Profile from the live system. It performs a tool
// scan via the supplied service and reads favorites/custom packs
// from disk.
func Build(ctx context.Context, svc *service.ToolService, _ *config.Config, opts BuildOptions) (*Profile, error) {
	if svc == nil {
		return nil, errors.New("envid.Build: service is required")
	}

	tools, _, _, err := svc.LoadAndResolveCached(ctx, false)
	if err != nil {
		return nil, fmt.Errorf("envid.Build: scanning tools: %w", err)
	}

	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}

	p := &Profile{
		SchemaVersion: SchemaVersion,
		Clim: ClimInfo{
			Version: build.VersionOnly(),
			Commit:  build.Commit,
		},
		GeneratedAt:     now.UTC(),
		OS:              osInfo(),
		PackageManagers: pmStatusMap(),
		Tools:           collectTools(tools),
		Favorites:       collectFavorites(),
		Packs:           collectCustomPacks(),
	}

	canonicalize(p)
	p.Hash = ComputeHash(p)
	return p, nil
}

func osInfo() OSInfo {
	return OSInfo{
		GOOS:   runtime.GOOS,
		Arch:   runtime.GOARCH,
		Distro: detectDistro(),
	}
}

func pmStatusMap() map[string]bool {
	out := make(map[string]bool)
	for _, st := range registry.AllPMStatusForOS() {
		out[strings.ToLower(string(st.Source))] = st.Available
	}
	return out
}

func collectTools(tools []registry.Tool) []Tool {
	out := make([]Tool, 0, len(tools))
	for _, t := range tools {
		if !t.IsInstalled() {
			continue
		}
		entry := Tool{
			Name:     t.Name,
			Category: t.Category,
		}
		if primary := t.PrimaryInstance(); primary != nil {
			entry.Version = primary.Version
			entry.Source = string(primary.Source)
		}
		out = append(out, entry)
	}
	// Sorting is intentionally omitted here — Build calls
	// canonicalize(p) after collectTools, which sorts and dedupes
	// in one place. Doing it twice was redundant and risked
	// behavioural drift between the two paths.
	return out
}

func collectFavorites() []string {
	names, err := favorites.Load()
	if err != nil || len(names) == 0 {
		return nil
	}
	// dedupSorted (canonicalize helper) trims, dedupes, and sorts —
	// yields a stable favorite list that doesn't perturb the hash
	// from manual file edits.
	return dedupSorted(names)
}

func collectCustomPacks() []Pack {
	packs, err := custompacks.Load()
	if err != nil || len(packs) == 0 {
		return nil
	}
	out := make([]Pack, 0, len(packs))
	for _, p := range packs {
		out = append(out, Pack{
			Name:        p.Name,
			DisplayName: p.DisplayName,
			Tools:       p.ToolNames,
		})
	}
	// Final canonicalize pass via dedupSortPacksByName trims,
	// dedupes, and sorts in one place — keeps Build's output
	// shape identical to what Decode/ReadFile produce.
	return dedupSortPacksByName(out)
}
