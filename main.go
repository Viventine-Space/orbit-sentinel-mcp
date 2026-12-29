package main

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"os"

	"github.com/joho/godotenv"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// version is stamped by GoReleaser via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	// JSON lines to stdout: the container logged nothing at all until 0.6.7 (B-08).
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "-v" || os.Args[1] == "version") {
		fmt.Println("orbit-sentinel-mcp " + version)
		return
	}

	_ = godotenv.Load() // optional — .env not required

	if addr := os.Getenv("MCP_HTTP_ADDR"); addr != "" {
		slog.Info("orbit-sentinel-mcp starting", "version", version, "transport", "http", "addr", addr,
			"api_url", NewAPIClient().BaseURL, "stateless", true, "anon_rate_limit_per_min", 30)
		if err := runHTTP(addr); err != nil {
			log.Fatal(err)
		}
		return
	}

	client := NewAPIClient()
	server := newServer(client)

	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}

func newServer(client *APIClient) *mcp.Server {
	server := mcp.NewServer(
		&mcp.Implementation{
			Name:    "orbit-sentinel",
			Version: version,
		},
		&mcp.ServerOptions{
			Instructions: `Orbit Sentinel: 190,000+ space regulatory filings and public comments from the FCC, ITU, UNOOSA and FAA.

## CRITICAL RULES — follow these without exception
1. ONLY state facts that appear in tool results. Never infer dates, names, acronyms, or relationships not in the data. This ban covers "general knowledge" asides too — labeling a claim as "outside the database" does NOT make it permissible. Never state outside-knowledge facts about any entity, filing, sanctions/export-control designation, or event. (Model memory misattributes exactly these details — e.g. which list an entity is on.)
2. When a field shows "-" or is absent, say "not available in database" — do NOT guess or fill in from general knowledge.
3. Always cite the filing ID or entity ID when making claims about specific filings or entities.
4. If a search returns no results, say "No matching data found in the Orbit Sentinel database." You MAY point the user to the authoritative external source for that data category (a bare pointer only — no claims about what they will find there).
5. Spectrum and earth-station rows come from the FCC's own record (ICFS, every year; the older IBFS, to June 2025, only where ICFS has none) and carry that source; say so when you use them. Summaries are written by software and not checked against the source: say so when you rely on one, and prefer the filing's documents.
6. This database does NOT cover: FCC experimental licenses (ELS), FCC terrestrial licenses (ULS), NOAA remote sensing licenses (CRSRA), or NTIA federal spectrum assignments. Say so when relevant, and refer the user to the authoritative source (e.g. NOAA's Office of Space Commerce for CRSRA) without asserting any facts about its contents.
7. Do not characterize a filing as someone's "first" or "only" filing unless the database search confirms no earlier filings exist.
8. Do not invent acronyms or abbreviations not present in the data.

## Tool Strategy (follow this order)
1. **Start with "research"** for any question — it searches filings, entities, and semantic text in parallel (one call instead of three).
2. Use **get_filing_detail** or **get_entity_profile** only when you have a specific UUID from research results and need full details.
3. Use **search_filings** or **search_entities** directly only when you need specific filter combinations (docket, agency+type, etc.) that research doesn't cover.
4. Use **search_semantic** directly only for targeted natural-language queries with specific filters (date range, agency).
5. Use **get_top_filers**, **get_filing_distribution**, or **get_filing_trends** for analytical questions about filing volumes, rankings, trends, or emerging players.

## Valid Filter Values
Agencies: FCC, ITU, UN_OOSA, FAA_AST, NOAA, NTIA, OFCOM_UK, CNES_FR, ACMA_AU, USPTO, OTHER (SEC filings: use search_sec_filings, not an agency filter)
Filing types: SATELLITE_LICENSE, EARTH_STATION_PERMIT, EXPERIMENTAL_LICENSE, SPECIAL_TEMPORARY_AUTH, LAUNCH_LICENSE, REENTRY_LICENSE, REMOTE_SENSING_LICENSE, SPECTRUM_COORDINATION, ADVANCE_PUBLICATION, ORBITAL_DEBRIS_PLAN, ENVIRONMENTAL_ASSESSMENT, MODIFICATION, RENEWAL, TRANSFER_OF_CONTROL, COMMENT, OPPOSITION, EX_PARTE, PETITION, REGISTRATION, OTHER
Statuses: FILED, ACCEPTED, PUBLIC_NOTICE, COMMENT_PERIOD, UNDER_REVIEW, GRANTED, DENIED, DISMISSED, WITHDRAWN, EXPIRED, CANCELLED, UNKNOWN

GRANTED is the agency's decision; it does not mean the authorization is still in force. For FCC space and earth stations the results say so in words ("Granted, in force until ...", "Granted, ended on ...", "Granted, replaced by ..."). When they say only "Granted" or GRANTED, whether it is still in force is not available. To list what is in force today, use in_force=true on search_filings.

## Tips
- Filing dates use YYYY-MM-DD format
- Entity search supports fuzzy name matching
- Semantic search uses cosine similarity (default threshold 0.5)
- Use count_only=true on search_filings when you just need a count`,
		},
	)

	registerTools(server, client)
	registerResources(server, client)
	registerPrompts(server, client)

	return server
}
