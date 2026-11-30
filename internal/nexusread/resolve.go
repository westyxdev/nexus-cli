// Package nexusread performs a live read of a project's resource values for
// injection: it prefers live Nexus over the cached .wx snapshot, falling back
// atomically to the cache on any non-auth fetch error. See CONTEXT.md "Live read".
package nexusread

import (
	"context"
	"errors"
	"time"

	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/wxfile"
	"github.com/westyxdev/nexus-cli/internal/wxmap"
)

// Source reports where the resolved values came from.
type Source int

const (
	// SourceOnline means every service's values were fetched live from Nexus.
	SourceOnline Source = iota
	// SourceCached means the values came from the .wx snapshot - either no API
	// was supplied, or a fetch failed and the read fell back atomically.
	SourceCached
)

// ResourceAPI is the read seam. *api.Client satisfies it.
type ResourceAPI interface {
	ListAllResources(ctx context.Context, serviceID string) ([]api.Resource, error)
}

// Resolve returns the freshest resource values for the services in wx.
//
// With a non-nil api it fetches each service's resources live under the given
// timeout. Atomic fallback: if any fetch fails with a non-auth error, the
// entire result comes from wx's cached snapshot and the source is SourceCached.
// An auth error (clierror code 3) is fatal and returned as clierror.ErrAuth.
// With a nil api the cached snapshot is returned unconditionally.
func Resolve(ctx context.Context, wx wxfile.File, api ResourceAPI, timeout time.Duration) ([]wxfile.Resource, Source, error) {
	if api == nil {
		return wx.Resources, SourceCached, nil
	}

	fetchCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var fresh []wxfile.Resource
	for _, svc := range wx.Services {
		rs, err := api.ListAllResources(fetchCtx, svc.ID)
		if err != nil {
			var cliErr *clierror.CLIError
			if errors.As(err, &cliErr) && cliErr.Code == 3 {
				return nil, SourceCached, clierror.ErrAuth("✗ Developer credentials expired or missing. Run 'westyx dev setup' to refresh.")
			}
			return wx.Resources, SourceCached, nil
		}
		fresh = append(fresh, wxmap.Resources(svc.Name, rs)...)
	}
	return fresh, SourceOnline, nil
}
