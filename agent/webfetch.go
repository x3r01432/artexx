package agent

import (
	"github.com/Autumn-27/artex/internal/webfetch"
	"github.com/Autumn-27/norma/agentcore"
	actool "github.com/Autumn-27/norma/tool"
)

// newAgentSession installs ARTEX's resource-guarded Bash tool, configurable
// WebFetch, and optional Parallel AI tools (when PARALLEL_API_KEY is set) before
// the SDK builds the registry, so every agent role gets consistent guards and
// capabilities.
func newAgentSession(opts agentcore.Options) *agentcore.Session {
	if opts.Tools == nil {
		opts.Tools = guardedDefaultTools()
	} else if opts.EnableWebFetch {
		opts.Tools = append([]actool.CoreTool{}, opts.Tools...)
	}
	if opts.EnableWebFetch {
		opts.EnableWebFetch = false
		opts.Tools = append(opts.Tools, webfetch.New(actool.WebFetchConfig{
			Proxy:       opts.WebFetchProxy,
			CACert:      opts.WebFetchCACert,
			InsecureTLS: opts.WebFetchInsecureTLS,
		}))
	}
	if pt := parallelToolsFromEnv(); len(pt) > 0 {
		opts.Tools = appendMissingTools(opts.Tools, pt)
	}
	return agentcore.NewSession(opts)
}
