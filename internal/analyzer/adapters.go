package analyzer

import (
	"fmt"
	"sort"
	"strings"
)

func init() { MustRegister(adaptersAnalyzer{}) }

type adaptersAnalyzer struct{}

func (adaptersAnalyzer) Meta() Meta {
	return Meta{
		ID:    "outside-adapters",
		Title: "External Client Imports Outside Adapters",

		Summary:     "Finds outside clients (HTTP, databases, SDKs) used outside their adapter code.",
		Scope:       "component",
		DefaultMode: ModeBlock,
	}
}

// externalClientLibs lists third-party clients and ORMs only. Standard-library
// packages (Go net/http and database/sql, .NET System.Net.Http) are not here:
// handlers and servers use them by design, so flagging them fires in nearly
// every service.
var externalClientLibs = []string{
	"requests", "httpx", "aiohttp", "urllib3", "psycopg", "psycopg2", "sqlalchemy", "pymongo", "redis",
	"axios", "got", "node-fetch", "pg", "mysql2", "mongoose", "ioredis",
	"Npgsql", "Microsoft.Data.SqlClient", "Dapper",
	"reqwest", "sqlx", "diesel",
}

var defaultAdapterGlobs = []string{
	"**/adapter/**", "**/adapters/**", "**/client/**", "**/clients/**",
	"**/store/**", "**/storage/**", "**/db/**", "**/http/**", "**/server/**",
}

func (adaptersAnalyzer) Run(in Input) ([]Finding, error) {
	g, err := buildComponentGraph(in)
	if err != nil {
		return nil, err
	}
	allowed := in.AllowedIn
	if len(allowed) == 0 {
		allowed = defaultAdapterGlobs
	}

	// Map external client lib -> set of non-adapter components importing it.
	libComps := map[string]map[string]bool{}
	for _, f := range g.OwnedFiles {
		if matchAnyGlob(allowed, f) {
			continue
		}
		comp := g.FileOwner[f]
		for _, imp := range g.Imports[f] {
			if imp.Path != "" {
				continue // internal import
			}
			for _, lib := range externalClientLibs {
				if imp.Raw == lib || strings.HasPrefix(imp.Raw, lib+".") || strings.HasPrefix(imp.Raw, lib+"/") {
					if libComps[lib] == nil {
						libComps[lib] = map[string]bool{}
					}
					libComps[lib][comp] = true
				}
			}
		}
	}

	var libs []string
	for lib := range libComps {
		libs = append(libs, lib)
	}
	sort.Strings(libs)

	var out []Finding
	for _, lib := range libs {
		comps := libComps[lib]
		if len(comps) <= 1 {
			continue
		}
		names := make([]string, 0, len(comps))
		for c := range comps {
			names = append(names, c)
		}
		sort.Strings(names)
		out = append(out, Finding{
			Code:      "AUDIT-OUTSIDE-ADAPTERS",
			Component: names[0],
			Path:      names[0],
			Metric:    float64(len(names)),
			Message:   fmt.Sprintf("external client %q imported directly by %d non-adapter components (%s); route through a single adapter component", lib, len(names), strings.Join(names, ", ")),
		})
	}
	return out, nil
}
