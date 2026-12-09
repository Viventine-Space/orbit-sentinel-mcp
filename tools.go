package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// --- Tool input types ---

type searchFilingsInput struct {
	Query          string `json:"q,omitempty" jsonschema:"Search query for filing titles and summaries"`
	Agency         string `json:"agency,omitempty" jsonschema:"Filter by source agency, one of: ACMA_AU, CNES_FR, FAA_AST, FCC, ITU, NOAA, NTIA, OFCOM_UK, OTHER, STATE_AK, STATE_FL, STATE_TX, STATE_VA, UN_OOSA, USPTO. SEC filings are not here: use search_sec_filings"`
	Type           string `json:"type,omitempty" jsonschema:"Filter by filing type, one of: ADVANCE_PUBLICATION, COMMENT, EARTH_STATION_PERMIT, ENVIRONMENTAL_ASSESSMENT, EXPERIMENTAL_LICENSE, EX_PARTE, LAUNCH_LICENSE, MODIFICATION, OPPOSITION, ORBITAL_DEBRIS_PLAN, OTHER, PETITION, REENTRY_LICENSE, REGISTRATION, REMOTE_SENSING_LICENSE, RENEWAL, SATELLITE_LICENSE, SPECIAL_TEMPORARY_AUTH, SPECTRUM_COORDINATION, TRANSFER_OF_CONTROL. For FCC application types such as SES-LIC use source_id_prefix"`
	Status         string `json:"status,omitempty" jsonschema:"Filing (application) status, one of: ACCEPTED, CANCELLED, COMMENT_PERIOD, DENIED, DISMISSED, EXPIRED, FILED, GRANTED, PUBLIC_NOTICE, UNDER_REVIEW, UNKNOWN, WITHDRAWN"`
	Docket         string `json:"docket,omitempty" jsonschema:"Filter by docket number, e.g. 22-271 (also accepts 'IB Docket No. 22-271', RM-11348, FAA-2024-2006)"`
	SourceID       string `json:"source_id,omitempty" jsonschema:"Agency file number, exact match (e.g. SAT-LOA-20200526-00055, LLO-22-126)"`
	SourceIDPrefix string `json:"source_id_prefix,omitempty" jsonschema:"File-number prefix: an application type (SES-LIC, SAT-LOA, SES-T/C, LLO), narrowed by year (SES-LIC-2024, VOL-23), a whole file number to include its revisions (VOL-23-129), or a UN document series (ST/SG/SER.E/12, A/AC.105)"`
	CallSign       string `json:"call_sign,omitempty" jsonschema:"FCC station call sign, e.g. E970199 or ANIK D (case-insensitive): every filing for that earth or space station. A call sign is a station, not a filing id; use this instead of get_filing_detail"`
	EntityID       string `json:"entity_id,omitempty" jsonschema:"Applicant entity UUID (from search_entities): filings this entity filed"`
	Administration string `json:"administration,omitempty" jsonschema:"ITU only: notifying administration code, e.g. USA, CHN, F, G, D (case-insensitive)"`
	BIUAfter       string `json:"brought_into_use_after,omitempty" jsonschema:"ITU only: networks brought into use on or after this date (YYYY-MM-DD). For ITU networks filed_after/filed_before filter the first notification's receipt date instead"`
	BIUBefore      string `json:"brought_into_use_before,omitempty" jsonschema:"ITU only: networks brought into use on or before this date (YYYY-MM-DD)"`
	FiledAfter     string `json:"filed_after,omitempty" jsonschema:"Minimum filed date (YYYY-MM-DD)"`
	FiledBefore    string `json:"filed_before,omitempty" jsonschema:"Maximum filed date (YYYY-MM-DD)"`
	Page           int    `json:"page,omitempty" jsonschema:"Page number (default 1)"`
	PerPage        int    `json:"per_page,omitempty" jsonschema:"Results per page (default 10, max 100)"`
	CountOnly      bool   `json:"count_only,omitempty" jsonschema:"If true, return only {total: N} without fetching rows"`
}

type getFilingInput struct {
	ID string `json:"id" jsonschema:"Filing UUID or agency file number (e.g. SES-STA-20250604-00870, LLO-22-126). A file number shared by several filings returns an error listing their UUIDs. Not a call sign: for a station call sign such as E970199 use get_fcc_station, or search_filings call_sign for its filings. Not an SEC accession number (0001415404-26-000042): use search_sec_filings accession_number"`
}

type searchSemanticInput struct {
	Query         string  `json:"query" jsonschema:"Natural language search query"`
	Limit         int     `json:"limit,omitempty" jsonschema:"Max results (default 10, max 50)"`
	Agency        string  `json:"agency,omitempty" jsonschema:"Filter by source agency, one of: ACMA_AU, CNES_FR, FAA_AST, FCC, ITU, NOAA, NTIA, OFCOM_UK, OTHER, STATE_AK, STATE_FL, STATE_TX, STATE_VA, UN_OOSA, USPTO. SEC filings are not here: use search_sec_filings"`
	MinSimilarity float64 `json:"min_similarity,omitempty" jsonschema:"Minimum cosine similarity threshold (default 0.5)"`
	FiledAfter    string  `json:"filed_after,omitempty" jsonschema:"Minimum filed date (YYYY-MM-DD)"`
	FiledBefore   string  `json:"filed_before,omitempty" jsonschema:"Maximum filed date (YYYY-MM-DD)"`
}

type searchEntitiesInput struct {
	Query   string `json:"q,omitempty" jsonschema:"Fuzzy search on entity name and aliases"`
	Type    string `json:"type,omitempty" jsonschema:"Filter by entity type, one of: company, individual, government, corporation"`
	Country string `json:"country,omitempty" jsonschema:"Filter by country: an ISO code (US, GB, FR) or a country name (United States, France); the API maps either to the stored spellings"`
	Page    int    `json:"page,omitempty" jsonschema:"Page number (default 1)"`
	PerPage int    `json:"per_page,omitempty" jsonschema:"Results per page (default 25, max 100)"`
}

type getEntityProfileInput struct {
	ID          string `json:"id" jsonschema:"Entity UUID"`
	FiledAfter  string `json:"filed_after,omitempty" jsonschema:"Filter filing stats to filings after this date (YYYY-MM-DD)"`
	FiledBefore string `json:"filed_before,omitempty" jsonschema:"Filter filing stats to filings before this date (YYYY-MM-DD)"`
}

type searchSpectrumInput struct {
	FreqLowMHz   string `json:"freq_low_mhz,omitempty" jsonschema:"Lower bound of the band to search, in MHz"`
	FreqHighMHz  string `json:"freq_high_mhz,omitempty" jsonschema:"Upper bound of the band to search, in MHz"`
	Agency       string `json:"agency,omitempty" jsonschema:"Filter by source agency; only FCC has frequency records today"`
	Direction    string `json:"direction,omitempty" jsonschema:"uplink (the ground station transmits) or downlink (it receives)"`
	Polarization string `json:"polarization,omitempty" jsonschema:"FCC polarization code (e.g. L, R, H, V)"`
	Holder       string `json:"holder,omitempty" jsonschema:"Substring match on the filing's applicant (entity name)"`
	Limit        int    `json:"limit,omitempty" jsonschema:"Max rows returned (default 50, max 500). The response total is the full match count regardless of limit; rows cannot be paged, so answer counting questions from total. Output keeps the rows that fit in about 40 KB and says how many it left out"`
}

type searchSECInput struct {
	Ticker          string `json:"ticker,omitempty" jsonschema:"Company ticker (e.g. ASTS)"`
	CIK             string `json:"cik,omitempty" jsonschema:"SEC CIK number"`
	Company         string `json:"company,omitempty" jsonschema:"Substring match on company name"`
	EntityID        string `json:"entity_id,omitempty" jsonschema:"Filter by resolved entity UUID"`
	FormType        string `json:"form_type,omitempty" jsonschema:"SEC form type (e.g. 8-K, 10-Q, 10-K)"`
	Since           string `json:"since,omitempty" jsonschema:"Only filings on/after this date (YYYY-MM-DD)"`
	Until           string `json:"until,omitempty" jsonschema:"Only filings on/before this date (YYYY-MM-DD)"`
	FullExcerpt     bool   `json:"full_excerpt,omitempty" jsonschema:"If true, show each row's full stored text excerpt (up to 4,000 characters) instead of a 200-character preview on the first 10 rows; pair with a small limit"`
	AccessionNumber string `json:"accession_number,omitempty" jsonschema:"SEC accession number, e.g. 0001415404-26-000042 (the 18 digits without dashes work too): fetch that one filing, e.g. one listed in an entity dossier"`
	Limit           int    `json:"limit,omitempty" jsonschema:"Max rows returned (default 50, max 100). The response total is the full match count regardless of limit; rows cannot be paged, so answer counting questions from total. Output keeps the rows that fit in about 40 KB and says how many it left out"`
}

type searchScreeningInput struct {
	EntityID      string `json:"entity_id,omitempty" jsonschema:"Filter by resolved entity UUID"`
	Name          string `json:"name,omitempty" jsonschema:"Substring match on entity or matched name"`
	List          string `json:"list,omitempty" jsonschema:"Substring match on screening list source (e.g. SDN, Entity List, ITAR)"`
	MinSimilarity string `json:"min_similarity,omitempty" jsonschema:"Minimum match similarity 0-1 (e.g. 0.9)"`
	Limit         int    `json:"limit,omitempty" jsonschema:"Max rows returned (default 50, max 500). The response total is the full match count regardless of limit; rows cannot be paged, so answer counting questions from total. Output keeps the rows that fit in about 40 KB and says how many it left out"`
}

type getDossierInput struct {
	ID                  string `json:"id" jsonschema:"Entity UUID"`
	IncludeFamily       bool   `json:"include_family,omitempty" jsonschema:"Roll the dossier up across the entity's corporate family (same legal entity grouped by shared CIK/FRN or matching name). Default false."`
	FamilyConfidence    string `json:"family_confidence,omitempty" jsonschema:"Family grouping strictness when include_family=true: 'high' (default; exact name / shared identifier) or 'medium' (also groups normalized-name matches like 'AT&T INC.' with 'AT&T Corp.')."`
	IncludeSubsidiaries bool   `json:"include_subsidiaries,omitempty" jsonschema:"Also roll up the entity's direct subsidiaries (from authoritative SEC Exhibit-21 / GCAT parent links). Default false."`
}

type searchSatellitesInput struct {
	Name           string `json:"name,omitempty" jsonschema:"Substring match on satellite name or alternate names, ignoring case, accents, spaces and punctuation (NOAA-16 matches NOAA 16 DEB)"`
	Operator       string `json:"operator,omitempty" jsonschema:"Substring match on operator name (e.g. SpaceX); note many rows use a country code (US, CIS, PRC) as the operator"`
	Country        string `json:"country,omitempty" jsonschema:"Operator country as a code or name: US, China (PRC, CN), Russia (CIS, RU), UK, Japan, India, France, Germany and ~40 more match every spelling the catalog uses for that country; CIS covers the USSR and Russia. Other values match exactly, case-insensitively. International organisations keep their own codes (ESA, ITSO, EUTE, SES, GLOB, ORB)"`
	OrbitClass     string `json:"orbit_class,omitempty" jsonschema:"Orbit class, exact uppercase value, one of: LEO (apogee below 2,000 km), MEO (perigee above 2,000 km and apogee below 35,000 km), GEO (perigee above 35,000 km and apogee below 36,500 km), HEO (perigee below 2,000 km and apogee above 35,000 km, e.g. GTO and Molniya), OTHER (any other orbit). Objects with no known perigee/apogee have no class and match none. Any other value returns 0 rows"`
	Status         string `json:"status,omitempty" jsonschema:"Orbital status: active (on orbit) or decayed; matches every catalog spelling of each"`
	ObjectType     string `json:"object_type,omitempty" jsonschema:"Object type: payload, rocket_body, debris, or unknown. Use payload to count satellites rather than all cataloged objects. unknown also matches ~340 merge-era rows with no type; payload/rocket_body/debris exclude them"`
	LaunchedAfter  string `json:"launched_after,omitempty" jsonschema:"Launch date on or after (YYYY-MM-DD)"`
	LaunchedBefore string `json:"launched_before,omitempty" jsonschema:"Launch date on or before (YYYY-MM-DD)"`
	DecayedAfter   string `json:"decayed_after,omitempty" jsonschema:"Decay/reentry date on or after (YYYY-MM-DD); only decayed objects have a decay date, so this also limits results to decayed objects"`
	DecayedBefore  string `json:"decayed_before,omitempty" jsonschema:"Decay/reentry date on or before (YYYY-MM-DD)"`
	CountOnly      bool   `json:"count_only,omitempty" jsonschema:"Return only total (the full match count), no rows. Use for any 'how many' question"`
	COSPAR         string `json:"cospar,omitempty" jsonschema:"COSPAR / international designator: a full one (1998-067A) matches that object; a launch designator without the piece letter (1998-067) matches every object from that launch"`
	NORAD          string `json:"norad,omitempty" jsonschema:"NORAD catalog id (integer)"`
	EntityID       string `json:"entity_id,omitempty" jsonschema:"Filter by resolved operator entity UUID"`
	Sort           string `json:"sort,omitempty" jsonschema:"Row order: launch_date, decay_date, name or norad, ascending; prefix - for descending (default -launch_date, newest first)"`
	Offset         int    `json:"offset,omitempty" jsonschema:"Rows to skip, for paging past the first limit rows (keep the same filters and sort)"`
	Limit          int    `json:"limit,omitempty" jsonschema:"Max rows returned (default 50, max 500). total always reports the full match count regardless of limit; page with offset. Output keeps the rows that fit in about 40 KB and says how many it left out"`
}

type searchFederalAwardsInput struct {
	Recipient string `json:"recipient,omitempty" jsonschema:"Substring match on recipient/company name (e.g. boeing)"`
	Agency    string `json:"agency,omitempty" jsonschema:"Substring match on awarding/sub/funding agency (e.g. NASA, Department of Defense)"`
	AwardType string `json:"award_type,omitempty" jsonschema:"Award type: 'contract' or 'idv'"`
	NAICS     string `json:"naics,omitempty" jsonschema:"NAICS code prefix (e.g. 5415 for computer systems design)"`
	EntityID  string `json:"entity_id,omitempty" jsonschema:"Filter by resolved recipient entity UUID"`
	MinAmount string `json:"min_amount,omitempty" jsonschema:"Minimum award amount in USD (e.g. 1000000000 for $1B+)"`
	Since     string `json:"since,omitempty" jsonschema:"Only awards starting on/after this date (YYYY-MM-DD)"`
	Limit     int    `json:"limit,omitempty" jsonschema:"Max rows returned (default 50, max 500). The response total is the full match count regardless of limit; rows cannot be paged, so answer counting questions from total. Output keeps the rows that fit in about 40 KB and says how many it left out"`
}

type searchGroundStationsInput struct {
	Near        string `json:"near,omitempty" jsonschema:"Proximity anchor as 'lat,lon' (e.g. '38.9,-77.0'); returns stations within radius_km ordered by distance"`
	RadiusKM    string `json:"radius_km,omitempty" jsonschema:"Search radius in km for near= (default 500)"`
	Name        string `json:"name,omitempty" jsonschema:"Substring match on station name / FCC call sign"`
	Band        string `json:"band,omitempty" jsonschema:"Satellite frequency band, one of: L, S, C, X, Ku, Ka, V, E. For fcc and the national registers a station matches only if one of its frequency ranges lies entirely within the band (V = 37,500-51,400 MHz); for source=extracted it is an exact match against the station's extracted band list"`
	Operator    string `json:"operator,omitempty" jsonschema:"Substring match on operator / licensee name"`
	EntityID    string `json:"entity_id,omitempty" jsonschema:"Filter by resolved operator entity UUID (the filing's applicant); fcc or extracted only"`
	State       string `json:"state,omitempty" jsonschema:"U.S. state or territory code of the station site (e.g. AK, HI); requires source=fcc"`
	AppType     string `json:"app_type,omitempty" jsonschema:"FCC application type of the station's filing, e.g. LIC, MOD, RWL, STA (SES- prefix optional); requires source=fcc"`
	FiledAfter  string `json:"filed_after,omitempty" jsonschema:"Station filing date on or after (YYYY-MM-DD); requires source=fcc"`
	FiledBefore string `json:"filed_before,omitempty" jsonschema:"Station filing date on or before (YYYY-MM-DD); requires source=fcc"`
	FreqMinMHz  string `json:"freq_min_mhz,omitempty" jsonschema:"Lower frequency bound in MHz: a station matches if one of its frequency ranges lies entirely within freq_min_mhz..freq_max_mhz. Use instead of band, not with it; not for source=extracted"`
	FreqMaxMHz  string `json:"freq_max_mhz,omitempty" jsonschema:"Upper frequency bound in MHz (see freq_min_mhz)"`
	CountOnly   bool   `json:"count_only,omitempty" jsonschema:"Return only total (the full match count), no rows. Use for any 'how many' question"`
	GroupBy     string `json:"group_by,omitempty" jsonschema:"'state' or 'operator': return counts per bucket instead of rows. source=fcc counts distinct call signs (total is the call signs matched); source=acma|ised|ofcom|extracted take 'operator' only and count distinct stations"`
	Source      string `json:"source,omitempty" jsonschema:"Dataset: 'fcc' (default; FCC IBFS earth-station filings through 2025-06-17, one row per call sign, reliable coordinates), or 'acma', 'ised' or 'ofcom' (Australian, Canadian or UK earth-station register)"`
	Limit       int    `json:"limit,omitempty" jsonschema:"Max rows returned (default 50, max 500). The response total is the full match count regardless of limit; rows cannot be paged, so answer counting questions from total. Output keeps the rows that fit in about 40 KB and says how many it left out"`
}

type spaceStationAuthorizationsInput struct {
	Operator       string `json:"operator,omitempty" jsonschema:"Substring match on operator name"`
	System         string `json:"system,omitempty" jsonschema:"Substring match on system name"`
	LicensingAdmin string `json:"licensing_admin,omitempty" jsonschema:"Substring match on licensing administration (e.g. Canada, United Kingdom)"`
	CallSign       string `json:"call_sign,omitempty" jsonschema:"FCC call sign (exact match, case-insensitive)"`
	EntityID       string `json:"entity_id,omitempty" jsonschema:"Filter by resolved operator entity UUID"`
	IsNGSO         *bool  `json:"is_ngso,omitempty" jsonschema:"true for NGSO systems, false for GSO"`
	Foreign        *bool  `json:"foreign,omitempty" jsonschema:"true for systems licensed by an administration other than the United States, false for U.S.-licensed systems (and rows with no licensing administration)"`
	Granted        *bool  `json:"granted,omitempty" jsonschema:"true for rows with an entry in the list's Grant column, false for rows without. The FCC fills it for U.S.-licensed systems too, so U.S. market access is granted=true with foreign=true"`
	CountOnly      bool   `json:"count_only,omitempty" jsonschema:"Return only total (the full match count), no rows. Use for any 'how many' question"`
	Limit          int    `json:"limit,omitempty" jsonschema:"Max rows returned (default 50, max 500). total always reports the full match count regardless of limit; rows cannot be paged. Output keeps the rows that fit in about 40 KB and says how many it left out"`
}

type getFCCStationInput struct {
	CallSign string `json:"call_sign" jsonschema:"FCC call sign of a space or earth station, e.g. E2266 or S2983. A pair written as S2983/3018 is read as its first call sign; each has its own history"`
	Date     string `json:"date,omitempty" jsonschema:"Read the station as it stood on this date (YYYY-MM-DD; default today; not in the future)"`
}

type researchInput struct {
	Question string `json:"question" jsonschema:"Natural language question about space regulatory filings, entities, or spectrum"`
	Focus    string `json:"focus,omitempty" jsonschema:"Optional focus area: filing, entity, spectrum, or general (default: general)"`
	Agency   string `json:"agency,omitempty" jsonschema:"Filter all sub-queries by agency (FCC, ITU, UN_OOSA). Recommended for agency-specific questions."`
}

type getTopFilersInput struct {
	Agency      string `json:"agency,omitempty" jsonschema:"Filter by agency (FCC, ITU, UN_OOSA)"`
	EntityType  string `json:"entity_type,omitempty" jsonschema:"Filter by entity type: company, individual, or government"`
	FiledAfter  string `json:"filed_after,omitempty" jsonschema:"Start date (YYYY-MM-DD)"`
	FiledBefore string `json:"filed_before,omitempty" jsonschema:"End date (YYYY-MM-DD)"`
	Limit       int    `json:"limit,omitempty" jsonschema:"Max entities (default 10, max 100)"`
}

type getFilingDistributionInput struct {
	Agency      string `json:"agency,omitempty" jsonschema:"Filter by agency (FCC, ITU, UN_OOSA)"`
	EntityType  string `json:"entity_type,omitempty" jsonschema:"Filter by entity type: company, individual, or government"`
	FiledAfter  string `json:"filed_after,omitempty" jsonschema:"Start date (YYYY-MM-DD)"`
	FiledBefore string `json:"filed_before,omitempty" jsonschema:"End date (YYYY-MM-DD)"`
}

type getFilingTrendsInput struct {
	Agency       string `json:"agency,omitempty" jsonschema:"Filter by agency (FCC, ITU, UN_OOSA)"`
	EntityType   string `json:"entity_type,omitempty" jsonschema:"Filter by entity type: company, individual, or government"`
	EntityID     string `json:"entity_id,omitempty" jsonschema:"Entity UUID for per-entity trends"`
	Periods      int    `json:"periods,omitempty" jsonschema:"Number of periods (default 2, max 12)"`
	PeriodMonths int    `json:"period_months,omitempty" jsonschema:"Months per period (default 12, max 60)"`
	TopMovers    int    `json:"top_movers,omitempty" jsonschema:"Top N entities by biggest change"`
}

type getLaunchHistoryInput struct {
	EntityID string `json:"entity_id" jsonschema:"Entity UUID to look up launch history for"`
	Vehicle  string `json:"vehicle,omitempty" jsonschema:"Filter by vehicle type (e.g., Falcon 9, Electron)"`
	Limit    int    `json:"limit,omitempty" jsonschema:"Max launches to return (default 20, max 100)"`
}

type getBondPortfolioInput struct {
	OrbitType string `json:"orbit_type,omitempty" jsonschema:"Filter by orbit type: NGSO or GSO"`
	Operator  string `json:"operator,omitempty" jsonschema:"Search operator name (partial match)"`
	EntityID  string `json:"entity_id,omitempty" jsonschema:"Filter by entity UUID"`
	Page      int    `json:"page,omitempty" jsonschema:"Page number (default 1)"`
	PerPage   int    `json:"per_page,omitempty" jsonschema:"Results per page (default 20, max 100)"`
}

type milestoneAdherenceInput struct {
	CallSign       string `json:"call_sign,omitempty" jsonschema:"Filter by FCC call sign (exact match)"`
	Classification string `json:"classification,omitempty" jsonschema:"Filter by classification: met|met_computed|met_late|pending|extended|waived|missed|verification_required|not_deployment_obligation|attribution_ambiguous|attribution_undetermined|unknown. 'missed_unverified' no longer exists — unverified adverse grades are now 'verification_required'"`
	IsNGSO         *bool  `json:"is_ngso,omitempty" jsonschema:"Filter by orbit type: true for NGSO, false for GSO"`
	Summary        bool   `json:"summary,omitempty" jsonschema:"If true, return aggregate counts for all systems by classification, split GSO/NGSO (is_ngso false/true); call_sign, classification, is_ngso and limit do not apply"`
	Limit          int    `json:"limit,omitempty" jsonschema:"Max rows returned (default 100, max 500). total is the full match count regardless of limit; rows cannot be paged, so narrow with call_sign, classification or is_ngso. Output keeps the rows that fit in about 40 KB and says how many it left out"`
}

// --- Response types for JSON parsing ---

type paginationData struct {
	Page       int `json:"page"`
	PerPage    int `json:"per_page"`
	Total      int `json:"total"`
	TotalPages int `json:"total_pages"`
}

type listEnvelope struct {
	Data       json.RawMessage `json:"data"`
	Pagination paginationData  `json:"pagination"`
}

type filingListItem struct {
	ID            string  `json:"id"`
	SourceAgency  string  `json:"source_agency"`
	SourceID      string  `json:"source_id"`
	FilingType    string  `json:"filing_type"`
	Title         *string `json:"title"`
	Status        string  `json:"status"`
	FiledDate     *string `json:"filed_date"`
	ApplicantName *string `json:"applicant_name"`
	BIUDate       *string `json:"brought_into_use_date"`
}

type entitySummary struct {
	ID            string  `json:"id"`
	CanonicalName string  `json:"canonical_name"`
	EntityType    *string `json:"entity_type"`
	Country       *string `json:"country"`
}

// sourcePassage is where the API read a value (Orbit Sentinel B18): the source
// object, the place in it, which parser read it, and our download link when
// the source is a stored document.
type sourcePassage struct {
	SourceObjectID string  `json:"source_object_id"`
	SourceSystem   string  `json:"source_system"`
	Locator        string  `json:"locator"`
	Parser         string  `json:"parser"`
	ParserVersion  string  `json:"parser_version"`
	FetchedAt      string  `json:"fetched_at"`
	DocumentURL    *string `json:"document_url"`
}

// passageCell says where a value was read, for a table cell: the source
// object, the place in it and the download link, or "-" (the IBFS import has
// no passage).
func passageCell(p *sourcePassage) string {
	if p == nil {
		return "-"
	}
	c := fmt.Sprintf("%s %s @ %s", p.SourceSystem, shortID(p.SourceObjectID), p.Locator)
	if p.DocumentURL != nil && *p.DocumentURL != "" {
		c += " (" + *p.DocumentURL + ")"
	}
	return mdCell(c)
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

type spectrumItem struct {
	FrequencyLow  *float64       `json:"frequency_low_mhz"`
	FrequencyHigh *float64       `json:"frequency_high_mhz"`
	Direction     *string        `json:"direction"`
	Polarization  *string        `json:"polarization"`
	Emission      *string        `json:"emission"`
	Source        *string        `json:"source"`
	SourcePassage *sourcePassage `json:"source_passage"`
}

type orbitalItem struct {
	OrbitType         *string  `json:"orbit_type"`
	AltitudeKm        *float64 `json:"altitude_km"`
	InclinationDeg    *float64 `json:"inclination_deg"`
	Eccentricity      *float64 `json:"eccentricity"`
	NumSatsPlanned    *int     `json:"num_satellites_planned"`
	ConstellationName *string  `json:"constellation_name"`
	OrbitalPlane      *string  `json:"orbital_plane"`
	Confidence        *string  `json:"confidence"`
}

type groundStationItem struct {
	StationName     *string        `json:"station_name"`
	Latitude        *float64       `json:"latitude"`
	Longitude       *float64       `json:"longitude"`
	AntennaDiameter *float64       `json:"antenna_diameter_m"`
	Source          *string        `json:"source"`
	SourcePassage   *sourcePassage `json:"source_passage"`
}

// authorizationItem is a licence or grant document published for the filing,
// as the API reads it (B9, B16).
type authorizationItem struct {
	DocumentKind      string  `json:"document_kind"`
	FileNumber        *string `json:"file_number"`
	CallSign          *string `json:"call_sign"`
	Licensee          *string `json:"licensee"`
	AuthorizationType *string `json:"authorization_type"`
	Disposition       *string `json:"disposition"`
	GrantDate         *string `json:"grant_date"`
	TermBegin         *string `json:"term_begin"`
	TermEnd           *string `json:"term_end"`
	Frequencies       []struct {
		FreqLowMHz           float64        `json:"frequency_low_mhz"`
		FreqHighMHz          float64        `json:"frequency_high_mhz"`
		Direction            *string        `json:"direction"`
		EmissionBandwidthMHz []float64      `json:"emission_bandwidth_mhz"`
		SourcePassage        *sourcePassage `json:"source_passage"`
	} `json:"frequencies"`
	Sites []struct {
		SiteID    *string  `json:"site_id"`
		Latitude  *float64 `json:"latitude"`
		Longitude *float64 `json:"longitude"`
	} `json:"sites"`
	Conditions []struct {
		Number int    `json:"number"`
		Text   string `json:"text"`
	} `json:"conditions"`
	SourcePassage *sourcePassage `json:"source_passage"`
}

type signalItem struct {
	SignalType  string   `json:"signal_type"`
	Description *string  `json:"description"`
	Severity    *string  `json:"severity"`
	Confidence  *float64 `json:"confidence"`
	DetectedAt  *string  `json:"detected_at"`
}

type attachmentItem struct {
	Filename    string  `json:"filename"`
	ContentType string  `json:"content_type"`
	FileSize    int     `json:"file_size_bytes"`
	PageCount   *int    `json:"page_count"`
	Stored      bool    `json:"stored"`
	DownloadURL *string `json:"download_url"`
}

type eventItem struct {
	EventType   string  `json:"event_type"`
	EventDate   *string `json:"event_date"`
	OldStatus   *string `json:"old_status"`
	NewStatus   *string `json:"new_status"`
	Description *string `json:"description"`
}

type relatedFilingItem struct {
	ID               string  `json:"id"`
	SourceID         string  `json:"source_id"`
	Title            *string `json:"title"`
	RelationshipType string  `json:"relationship_type"`
	Direction        string  `json:"direction"`
}

type filingDetail struct {
	ID               string              `json:"id"`
	SourceAgency     string              `json:"source_agency"`
	SourceID         string              `json:"source_id"`
	FilingType       string              `json:"filing_type"`
	Title            *string             `json:"title"`
	Summary          *string             `json:"summary"`
	SummaryLabel     *string             `json:"summary_label"`
	Status           string              `json:"status"`
	FiledDate        *string             `json:"filed_date"`
	EffectiveDate    *string             `json:"effective_date"`
	ExpirationDate   *string             `json:"expiration_date"`
	DocketNumber     *string             `json:"docket_number"`
	CallSign         *string             `json:"call_sign"`
	SourceURL        *string             `json:"source_url"`
	ExtractionStatus string              `json:"extraction_status"`
	Applicant        *entitySummary      `json:"applicant"`
	Attachments      []attachmentItem    `json:"attachments"`
	Events           []eventItem         `json:"events"`
	RelatedFilings   []relatedFilingItem `json:"related_filings"`
	SpectrumData     []spectrumItem      `json:"spectrum_data"`
	OrbitalParams    []orbitalItem       `json:"orbital_parameters"`
	GroundStations   []groundStationItem `json:"ground_stations"`
	Authorizations   []authorizationItem `json:"authorizations"`
	Signals          []signalItem        `json:"signals"`
}

type entityListItem struct {
	ID            string   `json:"id"`
	CanonicalName string   `json:"canonical_name"`
	Aliases       []string `json:"aliases"`
	EntityType    *string  `json:"entity_type"`
	Country       *string  `json:"country"`
	FCCFRN        *string  `json:"fcc_frn"`
	CoresFRN      *string  `json:"cores_frn"`
	FilingCount   int      `json:"filing_count"`
}

type relatedEntityItem struct {
	ID            string  `json:"id"`
	CanonicalName string  `json:"canonical_name"`
	EntityType    *string `json:"entity_type"`
	Country       *string `json:"country"`
	SharedDockets int     `json:"shared_dockets"`
}

type satelliteItem struct {
	Name          string  `json:"name"`
	NORADCatID    *int    `json:"norad_cat_id"`
	COSPARID      *string `json:"cospar_id"`
	OrbitClass    *string `json:"orbit_class"`
	OrbitalStatus *string `json:"orbital_status"`
}

type entityLinkItem struct {
	EntityID      string  `json:"entity_id"`
	CanonicalName string  `json:"canonical_name"`
	LinkType      string  `json:"link_type"`
	Confidence    *string `json:"confidence"`
}

type entityProfile struct {
	ID               string               `json:"id"`
	CanonicalName    string               `json:"canonical_name"`
	Aliases          []string             `json:"aliases"`
	EntityType       *string              `json:"entity_type"`
	Country          *string              `json:"country"`
	SECCIK           *string              `json:"sec_cik"`
	FCCFRN           *string              `json:"fcc_frn"`
	CoresFRN         *string              `json:"cores_frn"`
	Website          *string              `json:"website"`
	FilingCount      int                  `json:"filing_count"`
	FilingStats      map[string]int       `json:"filing_stats"`
	EarliestFiling   *string              `json:"earliest_filing"`
	LatestFiling     *string              `json:"latest_filing"`
	RelatedEntities  []relatedEntityItem  `json:"related_entities"`
	Satellites       []satelliteItem      `json:"satellites"`
	EntityLinks      []entityLinkItem     `json:"entity_links"`
	Dockets          []docketItem         `json:"dockets"`
	InsuranceRisk    *insuranceRiskData   `json:"insurance_risk,omitempty"`
	IndustryData     []marketDataItem     `json:"industry_data,omitempty"`
	ScreeningMatches []screeningMatchItem `json:"screening_matches,omitempty"`
}

type screeningMatchItem struct {
	ScreeningID string   `json:"screening_id"`
	Name        string   `json:"name"`
	Source      string   `json:"source"`
	MatchType   string   `json:"match_type"`
	Similarity  float32  `json:"similarity"`
	MatchedName string   `json:"matched_name"`
	Country     string   `json:"country,omitempty"`
	Programs    []string `json:"programs,omitempty"`
}

type insuranceRiskData struct {
	FAAMPL       *faaMPLData     `json:"faa_mpl,omitempty"`
	FCCBonds     *fccBondsData   `json:"fcc_bonds,omitempty"`
	LossHistory  []lossEventData `json:"loss_history,omitempty"`
	AnomalyCount int             `json:"anomaly_count"`
}

type faaMPLData struct {
	Licenses       []faaLicenseData `json:"licenses"`
	TotalLiability int64            `json:"total_liability_usd"`
}

type faaLicenseData struct {
	LicenseNumber  string  `json:"license_number"`
	Operator       string  `json:"operator"`
	VehicleType    string  `json:"vehicle_type"`
	LicenseType    string  `json:"license_type"`
	PreflightTPL   *int64  `json:"preflight_tpl_usd,omitempty"`
	FlightTPL      *int64  `json:"flight_tpl_usd,omitempty"`
	GovtProperty   *int64  `json:"govt_property_usd,omitempty"`
	ReentryTPL     *int64  `json:"reentry_tpl_usd,omitempty"`
	EffectiveDate  *string `json:"effective_date,omitempty"`
	ExpirationDate *string `json:"expiration_date,omitempty"`
}

type fccBondsData struct {
	ActiveBonds    int   `json:"active_bonds"`
	TotalBondValue int64 `json:"total_bond_value_usd"`
}

type lossEventData struct {
	Source    string `json:"source"`
	Type      string `json:"type"`
	Year      int    `json:"year"`
	Operator  string `json:"operator"`
	Vehicle   string `json:"vehicle"`
	Mission   string `json:"mission"`
	AmountUSD *int64 `json:"amount_usd,omitempty"`
}

type marketDataItem struct {
	Source     string   `json:"source"`
	Domain     string   `json:"domain"`
	RecordType string   `json:"record_type"`
	Year       int      `json:"year"`
	Operator   string   `json:"operator,omitempty"`
	Vehicle    string   `json:"vehicle,omitempty"`
	AmountUSD  *int64   `json:"amount_usd,omitempty"`
	Ratio      *float64 `json:"ratio,omitempty"`
	Count      *int     `json:"count,omitempty"`
}

type semanticSearchResponse struct {
	Results             []semanticResult `json:"results"`
	QueryEmbeddingModel string           `json:"query_embedding_model"`
	TotalChunksSearched int              `json:"total_chunks_searched"`
}

type semanticResult struct {
	FilingID      string  `json:"filing_id"`
	SourceID      string  `json:"source_id"`
	Title         *string `json:"title"`
	Summary       *string `json:"summary"`
	Similarity    float64 `json:"similarity"`
	MatchedChunk  string  `json:"matched_chunk"`
	Agency        string  `json:"agency"`
	FiledDate     *string `json:"filed_date"`
	ApplicantName *string `json:"applicant_name"`
}

type statusResponse struct {
	Status   string `json:"status"`
	Database struct {
		Connected         bool   `json:"connected"`
		ActiveConnections int    `json:"active_connections"`
		TotalConnections  int    `json:"total_connections"`
		DatabaseSize      string `json:"database_size"`
	} `json:"database"`
	Pipeline struct {
		Pending    int `json:"pending"`
		Processing int `json:"processing"`
		Completed  int `json:"completed"`
		Failed     int `json:"failed"`
	} `json:"pipeline"`
	Sources []struct {
		Agency    string `json:"agency"`
		LastCrawl string `json:"last_crawl"`
		DocsFound int    `json:"documents_found"`
		DocsNew   int    `json:"documents_new"`
	} `json:"sources"`
}

type topFilersResponse struct {
	Filers     []topFilerItem   `json:"filers"`
	TotalCount int              `json:"total_count"`
	Filters    analyticsFilters `json:"filters"`
}

type topFilerItem struct {
	Rank          int    `json:"rank"`
	EntityID      string `json:"entity_id"`
	CanonicalName string `json:"canonical_name"`
	FilingCount   int    `json:"filing_count"`
}

type filingDistributionResponse struct {
	Distribution []filingTypeCount `json:"distribution"`
	TotalCount   int               `json:"total_count"`
	Filters      analyticsFilters  `json:"filters"`
}

type filingTypeCount struct {
	FilingType string  `json:"filing_type"`
	Count      int     `json:"count"`
	Percentage float64 `json:"percentage"`
}

type trendsResponse struct {
	Periods   []trendPeriod `json:"periods"`
	TopMovers []trendMover  `json:"top_movers"`
	Filters   trendFilters  `json:"filters"`
}

type trendPeriod struct {
	PeriodStart string   `json:"period_start"`
	PeriodEnd   string   `json:"period_end"`
	FilingCount int      `json:"filing_count"`
	Delta       *int     `json:"delta"`
	PctChange   *float64 `json:"pct_change"`
}

type trendMover struct {
	EntityID      string   `json:"entity_id"`
	CanonicalName string   `json:"canonical_name"`
	CurrentCount  int      `json:"current_count"`
	PreviousCount int      `json:"previous_count"`
	Delta         int      `json:"delta"`
	PctChange     *float64 `json:"pct_change"`
}

type trendFilters struct {
	Agency       string `json:"agency"`
	EntityID     string `json:"entity_id"`
	Periods      int    `json:"periods"`
	PeriodMonths int    `json:"period_months"`
}

type analyticsFilters struct {
	Agency      string `json:"agency"`
	FiledAfter  string `json:"filed_after"`
	FiledBefore string `json:"filed_before"`
}

type docketItem struct {
	DocketNumber string `json:"docket_number"`
	FilingCount  int    `json:"filing_count"`
}

// --- Tool registration ---

// wrapAddTool wraps mcp.AddTool to stamp the tool name onto every request
// context. Downstream REST calls in cmd/mcp/client.go read the name back
// off the context and set X-MCP-Tool, which the API audit middleware records.
//
// Renamed from `addTool` after a runtime stack overflow at startup — when
// the helper shared a case-folded name with the SDK's `AddTool`, generic
// instantiation resolved the inner call to the helper itself instead of
// the SDK, causing infinite recursion. Distinct name avoids that whatever
// the root cause is.
func wrapAddTool[In, Out any](s *mcp.Server, tool *mcp.Tool, handler func(ctx context.Context, req *mcp.CallToolRequest, input In) (*mcp.CallToolResult, Out, error)) {
	name := tool.Name
	// Every Orbit Sentinel tool is a read-only query against the REST API;
	// revisit this blanket annotation if a mutating tool is ever added.
	if tool.Annotations == nil {
		tool.Annotations = &mcp.ToolAnnotations{}
	}
	tool.Annotations.ReadOnlyHint = true
	mcp.AddTool(s, tool, func(ctx context.Context, req *mcp.CallToolRequest, input In) (*mcp.CallToolResult, Out, error) {
		start := time.Now()
		res, out, err := handler(WithMCPTool(ctx, name), req, input)
		logToolCall(ctx, name, start, res, err)
		return res, out, err
	})
}

// logToolCall writes one line per tool call: tool, duration, outcome class,
// how the caller authenticated, the key prefix the API also logs and the size
// of the text returned. Never the arguments, the token or the result (B-08:
// the container had logged nothing since it started).
func logToolCall(ctx context.Context, tool string, start time.Time, res *mcp.CallToolResult, err error) {
	outcome := "ok"
	switch {
	case err != nil:
		outcome = "handler_error"
	case res != nil && res.IsError:
		outcome = classifyErrorText(firstText(res))
	}
	kind, prefix := callerKind(apiKeyFromContext(ctx))
	size := 0
	if res != nil {
		for _, c := range res.Content {
			if t, ok := c.(*mcp.TextContent); ok {
				size += len(t.Text)
			}
		}
	}
	slog.Info("tool call", "tool", tool, "ms", time.Since(start).Milliseconds(), "outcome", outcome, "auth", kind, "key_prefix", prefix, "bytes", size)
}

func firstText(res *mcp.CallToolResult) string {
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			return t.Text
		}
	}
	return ""
}

// classifyErrorText maps an error result's text to an outcome class using the
// API error shape ("API returned NNN: …").
func classifyErrorText(text string) string {
	if i := strings.Index(text, "API returned "); i >= 0 && len(text) >= i+16 {
		switch text[i+13] {
		case '4':
			return "api_4xx"
		case '5':
			return "api_5xx"
		}
	}
	if strings.Contains(text, "is required") || strings.Contains(text, "must be") {
		return "invalid_args"
	}
	if strings.Contains(text, "failed:") || strings.Contains(text, "context deadline") {
		return "transport"
	}
	return "error"
}

// callerKind reports none / key / jwt and the key prefix (the eight
// characters the API's audit log identifies a key by; empty for JWTs).
func callerKind(tok string) (string, string) {
	switch {
	case tok == "":
		return "none", ""
	case looksLikeJWT(tok):
		return "jwt", ""
	}
	p := strings.TrimPrefix(tok, "osk_")
	if len(p) > 8 {
		p = p[:8]
	}
	return "key", p
}

func registerTools(s *mcp.Server, client *APIClient) {
	wrapAddTool(s, &mcp.Tool{
		Name:        "research",
		Description: "Primary research tool — searches filings, entities, and semantic index in parallel. Use this FIRST for any question. Pass the agency parameter for agency-specific questions (e.g., agency=\"FCC\" for FCC questions).",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input researchInput) (*mcp.CallToolResult, any, error) {
		if input.Question == "" {
			return errorResult("Error: question is required"), nil, nil
		}
		result, err := client.Research(ctx, input.Question, input.Focus, input.Agency)
		if err != nil {
			return errorResult("Error: " + err.Error()), nil, nil
		}
		return textResult(formatResearch(result)), nil, nil
	})

	wrapAddTool(s, &mcp.Tool{
		Name:        "search_filings",
		Description: "Search space regulatory filings by keyword, agency, type, status, date range, agency file number (exact or prefix such as SES-LIC), FCC station call sign or applicant entity. Returns a paginated list of filings from FCC, ITU, UNOOSA, and other agencies.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input searchFilingsInput) (*mcp.CallToolResult, any, error) {
		params := map[string]string{
			"q": input.Query, "agency": input.Agency, "type": input.Type,
			"status": input.Status, "docket": input.Docket,
			"filed_after": input.FiledAfter, "filed_before": input.FiledBefore,
			"source_id": input.SourceID, "source_id_prefix": input.SourceIDPrefix, "call_sign": input.CallSign, "entity_id": input.EntityID,
			"administration": input.Administration, "brought_into_use_after": input.BIUAfter, "brought_into_use_before": input.BIUBefore,
		}
		if input.CountOnly {
			params["count_only"] = "true"
		}
		if input.Page > 0 {
			params["page"] = strconv.Itoa(input.Page)
		}
		perPage := input.PerPage
		if perPage <= 0 {
			perPage = 10
		}
		params["per_page"] = strconv.Itoa(perPage)
		data, err := client.SearchFilings(ctx, params)
		if err != nil {
			return errorResult("Error searching filings: " + err.Error()), nil, nil
		}
		if input.CountOnly {
			var countResp struct {
				Total int `json:"total"`
			}
			if err := json.Unmarshal(data, &countResp); err != nil {
				return errorResult("Error parsing count response: " + err.Error()), nil, nil
			}
			return textResult(fmt.Sprintf("**Total filings matching query:** %d", countResp.Total)), nil, nil
		}
		return textResult(formatFilingList(data)), nil, nil
	})

	wrapAddTool(s, &mcp.Tool{
		Name:        "get_filing_detail",
		Description: "Get full details of a specific regulatory filing, by UUID or agency file number: dates, parties, documents, related filings, and for FCC earth-station filings the spectrum and sites from the FCC's own record (the ICFS Schedule B, every year, each value with where it was read; the IBFS import to June 2025 only where ICFS has none) and the licence and grant documents with their frequencies and conditions. Summaries are labelled as written by software and not checked against the source.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input getFilingInput) (*mcp.CallToolResult, any, error) {
		data, err := client.GetFiling(ctx, input.ID)
		if err != nil {
			return errorResult("Error fetching filing: " + err.Error()), nil, nil
		}
		return textResult(formatFiling(data)), nil, nil
	})

	wrapAddTool(s, &mcp.Tool{
		Name:        "get_fcc_station",
		Description: "Look up an FCC call sign (space station or earth station) as it stood on a date, default today: whether a grant was in force, who held it, the authorizations in force with the sites and frequencies each filing states, the special temporary authorities in force, and the call sign's whole history: each granted filing, when it was in force and how it ended, and each holder between completed assignments. Worked out from the FCC's records (ICFS, the IBFS bulk file to June 2025, Actions Taken notices). Use for 'was E190825 licensed on 2020-01-01, and to whom?' or 'what is in force under S2983 today?'. For every filing under a call sign, granted or not, use search_filings call_sign.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input getFCCStationInput) (*mcp.CallToolResult, any, error) {
		data, err := client.GetFCCStation(ctx, strings.TrimSpace(input.CallSign), input.Date)
		if err != nil {
			return errorResult("Error fetching FCC station: " + err.Error()), nil, nil
		}
		return textResult(formatFCCStation(data)), nil, nil
	})

	wrapAddTool(s, &mcp.Tool{
		Name:        "search_semantic",
		Description: "Semantic vector search across filing text using natural language. Uses nomic-embed-text-v1.5 embeddings to find filings by meaning, not just keywords. Note: FCC filings have limited embedding coverage — use search_filings for FCC keyword search.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input searchSemanticInput) (*mcp.CallToolResult, any, error) {
		data, err := client.SearchSemanticFull(ctx, SemanticSearchParams(input))
		if err != nil {
			return errorResult("Error in semantic search: " + err.Error()), nil, nil
		}
		return textResult(formatSemanticResults(data)), nil, nil
	})

	wrapAddTool(s, &mcp.Tool{
		Name:        "search_entities",
		Description: "Search regulatory entities (companies, operators, manufacturers, governments) by name, type, or country. Supports fuzzy name matching.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input searchEntitiesInput) (*mcp.CallToolResult, any, error) {
		params := map[string]string{
			"q": input.Query, "type": input.Type, "country": input.Country,
		}
		if input.Page > 0 {
			params["page"] = strconv.Itoa(input.Page)
		}
		perPage := input.PerPage
		if perPage <= 0 {
			perPage = 10
		}
		params["per_page"] = strconv.Itoa(perPage)
		data, err := client.SearchEntities(ctx, params)
		if err != nil {
			return errorResult("Error searching entities: " + err.Error()), nil, nil
		}
		return textResult(formatEntityList(data)), nil, nil
	})

	wrapAddTool(s, &mcp.Tool{
		Name:        "get_entity_profile",
		Description: "Get a detailed entity profile including filing history by agency, related entities (co-filers), linked satellites, and cross-references.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input getEntityProfileInput) (*mcp.CallToolResult, any, error) {
		params := map[string]string{}
		if input.FiledAfter != "" {
			params["filed_after"] = input.FiledAfter
		}
		if input.FiledBefore != "" {
			params["filed_before"] = input.FiledBefore
		}
		data, err := client.GetEntityProfile(ctx, input.ID, params)
		if err != nil {
			return errorResult("Error fetching entity: " + err.Error()), nil, nil
		}
		return textResult(formatEntity(data)), nil, nil
	})

	wrapAddTool(s, &mcp.Tool{
		Name:        "get_system_status",
		Description: "Get system health status including database connectivity, pipeline queue depth, and per-source crawl health.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		data, err := client.GetStatus(ctx)
		if err != nil {
			return errorResult("Error fetching status: " + err.Error()), nil, nil
		}
		return textResult(formatStatus(data)), nil, nil
	})

	wrapAddTool(s, &mcp.Tool{
		Name:        "get_top_filers",
		Description: "Get the top filing entities ranked by number of filings. Filter by agency and date range. Use for questions about who files the most, biggest players, or filing rankings.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input getTopFilersInput) (*mcp.CallToolResult, any, error) {
		params := map[string]string{
			"agency": input.Agency, "entity_type": input.EntityType,
			"filed_after": input.FiledAfter, "filed_before": input.FiledBefore,
		}
		if input.Limit > 0 {
			params["limit"] = strconv.Itoa(input.Limit)
		}
		data, err := client.GetTopFilers(ctx, params)
		if err != nil {
			return errorResult("Error fetching top filers: " + err.Error()), nil, nil
		}
		return textResult(formatTopFilers(data)), nil, nil
	})

	wrapAddTool(s, &mcp.Tool{
		Name:        "get_filing_distribution",
		Description: "Get filing count distribution by filing type. Filter by agency and date range. Use for questions about what types of filings are most common.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input getFilingDistributionInput) (*mcp.CallToolResult, any, error) {
		params := map[string]string{
			"agency": input.Agency, "entity_type": input.EntityType,
			"filed_after": input.FiledAfter, "filed_before": input.FiledBefore,
		}
		data, err := client.GetFilingDistribution(ctx, params)
		if err != nil {
			return errorResult("Error fetching distribution: " + err.Error()), nil, nil
		}
		return textResult(formatFilingDistribution(data)), nil, nil
	})

	wrapAddTool(s, &mcp.Tool{
		Name:        "get_filing_trends",
		Description: "Get filing volume trends over time periods with optional top movers (entities with biggest changes). Use for questions about growth, trends, emerging players, or year-over-year comparisons.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input getFilingTrendsInput) (*mcp.CallToolResult, any, error) {
		params := map[string]string{"agency": input.Agency, "entity_type": input.EntityType, "entity_id": input.EntityID}
		if input.Periods > 0 {
			params["periods"] = strconv.Itoa(input.Periods)
		}
		if input.PeriodMonths > 0 {
			params["period_months"] = strconv.Itoa(input.PeriodMonths)
		}
		if input.TopMovers > 0 {
			params["top_movers"] = strconv.Itoa(input.TopMovers)
		}
		data, err := client.GetFilingTrends(ctx, params)
		if err != nil {
			return errorResult("Error fetching trends: " + err.Error()), nil, nil
		}
		return textResult(formatTrends(data)), nil, nil
	})

	// Launch history tool — queries faa_launch_operations via API
	wrapAddTool(s, &mcp.Tool{
		Name:        "get_launch_history",
		Description: "Get launch history for a space entity. Returns launches from the FAA/GCAT database including vehicle type, launch site, outcome, and date. Requires entity_id.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input getLaunchHistoryInput) (*mcp.CallToolResult, any, error) {
		if input.EntityID == "" {
			return errorResult("Error: entity_id is required"), nil, nil
		}
		params := map[string]string{"entity_id": input.EntityID}
		if input.Vehicle != "" {
			params["vehicle"] = input.Vehicle
		}
		if input.Limit > 0 {
			params["limit"] = strconv.Itoa(input.Limit)
		}
		data, err := client.GetLaunchHistory(ctx, params)
		if err != nil {
			return errorResult("Error fetching launch history: " + err.Error()), nil, nil
		}
		return textResult(formatLaunchHistory(data)), nil, nil
	})

	// Bond portfolio tool — FCC surety bonds + FAA financial responsibility
	wrapAddTool(s, &mcp.Tool{
		Name: "get_bond_portfolio",
		// The old description advertised "active/theoretical bond amounts" as
		// two flavours of the same thing, which is how a summarising client
		// came to quote our 25.165 arithmetic as an operator's posted bond.
		// Posted and computed are different claims and the schema says so.
		Description: "Get FCC surety bond portfolio for satellite operators. Two distinct figures per operator: the POSTED bond, which is an amount an FCC document states and is absent for most authorizations, and the COMPUTED 47 CFR 25.165 liability, which is Orbit Sentinel's own arithmetic and is not a bond anyone has posted. Never report a computed figure as an operator's actual bond, and read 'not documented' as unknown rather than zero. Also returns summary statistics and FAA financial responsibility data. Use for questions about satellite operator financial obligations, bond compliance, or TPL coverage.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input getBondPortfolioInput) (*mcp.CallToolResult, any, error) {
		// Always fetch summary
		summary, summaryErr := client.GetBondSummary(ctx)

		// Fetch portfolio with filters
		params := map[string]string{}
		if input.OrbitType != "" {
			params["orbit_type"] = input.OrbitType
		}
		if input.Operator != "" {
			params["operator"] = input.Operator
		}
		if input.EntityID != "" {
			params["entity_id"] = input.EntityID
		}
		if input.Page > 0 {
			params["page"] = strconv.Itoa(input.Page)
		}
		if input.PerPage > 0 {
			params["per_page"] = strconv.Itoa(input.PerPage)
		}
		portfolio, portfolioErr := client.GetBondPortfolio(ctx, params)

		// FAA financial responsibility for the named operator. The operator
		// name wins over entity_id: not every FAA order is linked to an entity.
		var faaData json.RawMessage
		switch {
		case input.Operator != "":
			faaData, _ = client.GetFinancialResponsibility(ctx, map[string]string{"operator": input.Operator, "per_page": "100"})
		case input.EntityID != "":
			faaData, _ = client.GetFinancialResponsibility(ctx, map[string]string{"entity_id": input.EntityID, "per_page": "100"})
		}

		return textResult(formatBondPortfolio(summary, summaryErr, portfolio, portfolioErr, faaData)), nil, nil
	})

	wrapAddTool(s, &mcp.Tool{
		Name:        "search_spectrum",
		Description: "Find which FCC filings use a frequency band, from the FCC's own record (the ICFS Schedule B, every year, each row with where it was read; the IBFS import to 2025-06-17 only for filings ICFS has none for). Given a range in MHz, returns the frequency ranges in FCC filings that overlap it, one row per filing and range, joined to the applicant — e.g. 'which earth stations receive 11700-12200 MHz?'. Filter by direction (uplink or downlink), polarization (the ICFS word, e.g. Horizontal and Vertical, or the IBFS code, e.g. Z), or holder name.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input searchSpectrumInput) (*mcp.CallToolResult, any, error) {
		params := map[string]string{
			"freq_low_mhz": input.FreqLowMHz, "freq_high_mhz": input.FreqHighMHz,
			"agency": input.Agency, "direction": input.Direction,
			"polarization": input.Polarization, "holder": input.Holder,
		}
		if input.Limit > 0 {
			params["limit"] = strconv.Itoa(input.Limit)
		}
		data, err := client.SearchSpectrum(ctx, params)
		if err != nil {
			return errorResult("Error searching spectrum: " + err.Error()), nil, nil
		}
		return textResult(formatRows(data, spectrumTable)), nil, nil
	})

	wrapAddTool(s, &mcp.Tool{
		Name:        "search_sec_filings",
		Description: "Search SEC filings for tracked space companies (8-K material events, 10-Q, 10-K). Filter by ticker, CIK, company name, resolved entity, form type, or date, or fetch one filing by accession number. Use for financial signals — e.g. recent 8-Ks for a satellite operator.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input searchSECInput) (*mcp.CallToolResult, any, error) {
		params := map[string]string{
			"ticker": input.Ticker, "cik": input.CIK, "company": input.Company,
			"entity_id": input.EntityID, "form_type": input.FormType, "since": input.Since, "until": input.Until,
			"accession_number": input.AccessionNumber,
		}
		if input.FullExcerpt {
			params["full_excerpt"] = "true"
		}
		if input.Limit > 0 {
			params["limit"] = strconv.Itoa(input.Limit)
		}
		data, err := client.SearchSECFilings(ctx, params)
		if err != nil {
			return errorResult("Error searching SEC filings: " + err.Error()), nil, nil
		}
		return textResult(formatRows(data, secTableFor(input.FullExcerpt))), nil, nil
	})

	wrapAddTool(s, &mcp.Tool{
		Name:        "search_screening",
		Description: "Check entities against consolidated sanctions / export-control screening lists (OFAC SDN, BIS Entity List, ITAR Debarred, etc.). Filter by entity, name, list source, or minimum match similarity. Use for compliance / due-diligence questions.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input searchScreeningInput) (*mcp.CallToolResult, any, error) {
		params := map[string]string{
			"entity_id": input.EntityID, "name": input.Name,
			"list": input.List, "min_similarity": input.MinSimilarity,
		}
		if input.Limit > 0 {
			params["limit"] = strconv.Itoa(input.Limit)
		}
		data, err := client.SearchScreening(ctx, params)
		if err != nil {
			return errorResult("Error searching screening lists: " + err.Error()), nil, nil
		}
		return textResult(formatRows(data, nil)), nil, nil
	})

	wrapAddTool(s, &mcp.Tool{
		Name:        "get_entity_dossier",
		Description: "Get a cross-source dossier for an entity (by UUID): regulatory filings, SEC financial signals, sanctions/export-control screening hits, and asset footprint (satellites, ground stations, federal awards, surety bonds) — counts plus recent samples in one call. The most complete single view of an operator. Set include_family=true to roll the totals up across the entity's corporate family.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input getDossierInput) (*mcp.CallToolResult, any, error) {
		params := map[string]string{}
		if input.IncludeFamily {
			params["include_family"] = "true"
		}
		if input.FamilyConfidence != "" {
			params["family_confidence"] = input.FamilyConfidence
		}
		if input.IncludeSubsidiaries {
			params["include_subsidiaries"] = "true"
		}
		data, err := client.GetEntityDossier(ctx, input.ID, params)
		if err != nil {
			return errorResult("Error fetching dossier: " + err.Error()), nil, nil
		}
		return textResult(formatJSON(data)), nil, nil
	})

	wrapAddTool(s, &mcp.Tool{
		Name:        "search_satellites",
		Description: "Search the satellite catalog (UCS + Space-Track SATCAT) by name, operator, country, orbit class, status, object type, launch or decay date range, COSPAR, or NORAD id. Joined to the resolved operator entity. Every response includes `total`, the full number of matching objects (rows are capped at 500 per call; page with offset), so answer counting questions from `total` — set count_only=true to skip the rows. Combine filters in one call instead of splitting the search, e.g. a constellation's payloads launched in a given year: name=<constellation>, object_type=payload, launched_after=<YYYY>-01-01, launched_before=<YYYY>-12-31, count_only=true. Use for counting a fleet or a segment, 'what does SpaceX have in LEO?', 'find NORAD 44713', or building an operator's fleet.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input searchSatellitesInput) (*mcp.CallToolResult, any, error) {
		params := map[string]string{
			"name": input.Name, "operator": input.Operator, "country": input.Country,
			"orbit_class": input.OrbitClass, "status": input.Status,
			"cospar": input.COSPAR, "norad": input.NORAD, "entity_id": input.EntityID,
			"object_type":    input.ObjectType,
			"launched_after": input.LaunchedAfter, "launched_before": input.LaunchedBefore,
			"decayed_after": input.DecayedAfter, "decayed_before": input.DecayedBefore,
			"sort": input.Sort,
		}
		if input.Offset > 0 {
			params["offset"] = strconv.Itoa(input.Offset)
		}
		if input.CountOnly {
			params["count_only"] = "true"
		}
		if input.Limit > 0 {
			params["limit"] = strconv.Itoa(input.Limit)
		}
		data, err := client.SearchSatellites(ctx, params)
		if err != nil {
			return errorResult("Error searching satellites: " + err.Error()), nil, nil
		}
		return textResult(formatRows(data, satelliteTable)), nil, nil
	})

	wrapAddTool(s, &mcp.Tool{
		Name:        "search_ground_stations",
		Description: "Search ground / earth stations by name, frequency band, operator, entity, U.S. state, or geographic proximity (near='lat,lon' within radius_km, ordered by great-circle distance). Defaults to the FCC earth stations: call signs from the ICFS records and Schedule B sites, every year, one row per call sign with where its site was read (the IBFS import, to 2025-06-17, only for a call sign ICFS has no site for); source=acma|ised|ofcom reads a national register. Each result is labeled with its source. group_by=state|operator returns call-sign counts per bucket (other sources: group_by=operator, station counts). Use for 'earth stations within 200km of 38.9,-77.0', 'how many V-band earth stations per state', or an operator's gateway footprint.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input searchGroundStationsInput) (*mcp.CallToolResult, any, error) {
		params := map[string]string{
			"near": input.Near, "radius_km": input.RadiusKM, "name": input.Name,
			"band": input.Band, "operator": input.Operator, "entity_id": input.EntityID,
			"state": input.State, "group_by": input.GroupBy, "source": input.Source,
			"app_type": input.AppType, "filed_after": input.FiledAfter, "filed_before": input.FiledBefore,
			"freq_min_mhz": input.FreqMinMHz, "freq_max_mhz": input.FreqMaxMHz,
		}
		if input.CountOnly {
			params["count_only"] = "true"
		}
		if input.Limit > 0 {
			params["limit"] = strconv.Itoa(input.Limit)
		}
		data, err := client.SearchGroundStations(ctx, params)
		if err != nil {
			return errorResult("Error searching ground stations: " + err.Error()), nil, nil
		}
		return textResult(formatRows(data, groundStationTable)), nil, nil
	})

	wrapAddTool(s, &mcp.Tool{
		Name:        "search_federal_awards",
		Description: "Search U.S. federal awards (USAspending contracts + IDVs) by recipient, agency, award type, NAICS, or minimum amount, joined to the resolved recipient entity. Ordered by award amount (largest first). Use for 'NASA contracts to Boeing over $1B' or an operator's federal funding footprint.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input searchFederalAwardsInput) (*mcp.CallToolResult, any, error) {
		params := map[string]string{
			"recipient": input.Recipient, "agency": input.Agency, "award_type": input.AwardType,
			"naics": input.NAICS, "entity_id": input.EntityID,
			"min_amount": input.MinAmount, "since": input.Since,
		}
		if input.Limit > 0 {
			params["limit"] = strconv.Itoa(input.Limit)
		}
		data, err := client.SearchFederalAwards(ctx, params)
		if err != nil {
			return errorResult("Error searching federal awards: " + err.Error()), nil, nil
		}
		return textResult(formatRows(data, nil)), nil, nil
	})

	wrapAddTool(s, &mcp.Tool{
		Name:        "milestone_adherence",
		Description: "FCC deployment milestone adherence (47 CFR 25.164): which authorized satellite systems met their deployment milestones. Grading is deliberately asymmetric — an adverse grade must be earned, a favourable grade must be labelled. 'missed' and 'met_late' appear only where a human verified a cited FCC document; otherwise the row reads 'verification_required', which asserts nothing about the operator and must not be reported as a miss. Favourable grades are never withheld, so read verification_status: 'arithmetic_corroborated' means the deployment counts independently agree — a computation, not a person, did the corroborating — and 'uncorroborated' means the arithmetic is SILENT, not that it disagrees; no favourable grade is currently contradicted by the data. computed_grade always carries the raw arithmetic even where classification withholds it. Filter by call_sign, classification, is_ngso; set summary=true for aggregate counts, which include withheld_adverse and uncorroborated_favourable.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input milestoneAdherenceInput) (*mcp.CallToolResult, any, error) {
		if input.Summary {
			data, err := client.GetMilestonesSummary(ctx)
			if err != nil {
				return errorResult("Error fetching milestone summary: " + err.Error()), nil, nil
			}
			return textResult(formatJSON(data)), nil, nil
		}
		params := map[string]string{"call_sign": input.CallSign, "classification": input.Classification}
		if input.IsNGSO != nil {
			params["is_ngso"] = strconv.FormatBool(*input.IsNGSO)
		}
		if input.Limit > 0 {
			params["limit"] = strconv.Itoa(input.Limit)
		}
		data, err := client.GetMilestones(ctx, params)
		if err != nil {
			return errorResult("Error fetching milestones: " + err.Error()), nil, nil
		}
		return textResult(formatRows(data, nil)), nil, nil
	})

	wrapAddTool(s, &mcp.Tool{
		Name:        "search_space_station_authorizations",
		Description: "Search the FCC Approved Space Station List (SSAL): U.S.-licensed space stations and foreign-licensed ones approved for U.S. market access, by operator, system, licensing administration, call sign, entity, orbit type (is_ngso), foreign licensing (foreign) and grant (granted). Each row carries us_market_access (granted and foreign). Every response includes `total`, the full match count; set count_only=true to skip the rows. Use for 'how many foreign NGSO systems have U.S. market access?' (is_ngso=true, foreign=true, granted=true, count_only=true) or 'is Telesat's system on the SSAL?'.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input spaceStationAuthorizationsInput) (*mcp.CallToolResult, any, error) {
		params := map[string]string{
			"operator": input.Operator, "system": input.System, "licensing_admin": input.LicensingAdmin,
			"call_sign": input.CallSign, "entity_id": input.EntityID,
		}
		for k, v := range map[string]*bool{"is_ngso": input.IsNGSO, "foreign": input.Foreign, "granted": input.Granted} {
			if v != nil {
				params[k] = strconv.FormatBool(*v)
			}
		}
		if input.CountOnly {
			params["count_only"] = "true"
		}
		if input.Limit > 0 {
			params["limit"] = strconv.Itoa(input.Limit)
		}
		data, err := client.SearchSpaceStationAuthorizations(ctx, params)
		if err != nil {
			return errorResult("Error searching space station authorizations: " + err.Error()), nil, nil
		}
		return textResult(formatRows(data, spaceStationTable)), nil, nil
	})
}

// formatJSON pretty-prints an API JSON response for the model to consume.
func formatJSON(data json.RawMessage) string {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return string(data)
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return string(data)
	}
	return string(b)
}

// maxToolOutputBytes caps the text one tool call hands the model. List tools
// used to pass the API's JSON through whole: up to 708 KB, with total
// serialized after the rows, so a client that cut the text (spacebench keeps
// 20 KB) lost the count it was told to answer from (BUGLIST day-3 #21).
const maxToolOutputBytes = 40 << 10

// rowTable renders list rows as a compact Markdown table, one line per row.
type rowTable struct {
	header string // header and separator lines
	row    func(i int, raw json.RawMessage) string
}

// formatRows renders a list response ({results|milestones|groups, total, ...}):
// the total first, any other top-level fields, then one line per row (t's
// table lines for results, compact JSON otherwise) until the text nears
// maxToolOutputBytes, then how many rows were left out. A response without a
// row list is pretty-printed as before.
func formatRows(data json.RawMessage, t *rowTable) string {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return formatJSON(data)
	}
	key := ""
	var rows []json.RawMessage
	for _, k := range []string{"results", "milestones", "groups"} {
		if raw, ok := top[k]; ok && json.Unmarshal(raw, &rows) == nil {
			key = k
			break
		}
	}
	if key == "" {
		return formatJSON(data)
	}
	if key != "results" {
		t = nil
	}

	var extra strings.Builder
	for _, k := range slices.Sorted(maps.Keys(top)) {
		if k == key || k == "total" {
			continue
		}
		fmt.Fprintf(&extra, "%s: %s\n", k, truncate(compactJSON(top[k]), 300))
	}

	var body strings.Builder
	if t != nil && len(rows) > 0 {
		body.WriteString(t.header)
	}
	budget := maxToolOutputBytes - extra.Len() - 512 // room for the first and last lines
	shown := 0
	for i, raw := range rows {
		var line string
		if t != nil {
			line = t.row(i, raw)
		} else {
			line = compactJSON(raw)
		}
		if body.Len()+len(line)+1 > budget {
			break
		}
		body.WriteString(line)
		body.WriteByte('\n')
		shown++
	}

	var b strings.Builder
	if total, ok := top["total"]; ok {
		fmt.Fprintf(&b, "Total matches: %s.", compactJSON(total))
	} else {
		fmt.Fprintf(&b, "Rows returned: %d.", len(rows))
	}
	switch {
	case len(rows) == 0:
		b.WriteString(" No rows returned.\n")
	case shown < len(rows):
		fmt.Fprintf(&b, " Showing %d of %d rows returned.\n", shown, len(rows))
	default:
		fmt.Fprintf(&b, " Showing %d rows.\n", shown)
	}
	b.WriteString(extra.String())
	if len(rows) > 0 {
		b.WriteString("\n")
		b.WriteString(body.String())
	}
	if shown < len(rows) {
		fmt.Fprintf(&b, "\n_%d rows omitted to fit the output limit; narrow the query. The total above is exact._\n", len(rows)-shown)
	}
	return b.String()
}

func compactJSON(raw json.RawMessage) string {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return string(raw)
	}
	return buf.String()
}

var secTable = secTableFor(false)

// secTableFor renders SEC filings with a 200-character excerpt on the first 10
// rows, or with each row's whole excerpt when full (full_excerpt=true).
func secTableFor(full bool) *rowTable {
	excerptHead := "Excerpt (first 10 rows)"
	if full {
		excerptHead = "Excerpt"
	}
	return &rowTable{
		header: "| Filed | Period | Form | Company | Ticker | CIK | Items | Accession | URL | Entity | " + excerptHead + " |\n" +
			"|---|---|---|---|---|---|---|---|---|---|---|\n",
		row: func(i int, raw json.RawMessage) string {
			var r struct {
				FormType        *string  `json:"form_type"`
				FiledDate       *string  `json:"filed_date"`
				PeriodOfReport  *string  `json:"period_of_report"`
				AccessionNumber *string  `json:"accession_number"`
				FilingURL       *string  `json:"filing_url"`
				Items           []string `json:"items"`
				TextExcerpt     string   `json:"text_excerpt"`
				Company         *string  `json:"company"`
				Ticker          *string  `json:"ticker"`
				CIK             *string  `json:"cik"`
				EntityID        *string  `json:"entity_id"`
			}
			_ = json.Unmarshal(raw, &r)
			items := strings.Join(r.Items, ",")
			if items == "" {
				items = "-"
			}
			excerpt := strings.Join(strings.Fields(r.TextExcerpt), " ")
			switch {
			case full:
				excerpt = mdCell(excerpt)
			case i < 10:
				excerpt = truncate(excerpt, 200)
			default:
				excerpt = ""
			}
			return fmt.Sprintf("| %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |",
				deref(r.FiledDate), deref(r.PeriodOfReport), deref(r.FormType), deref(r.Company), deref(r.Ticker), deref(r.CIK),
				mdCell(items), deref(r.AccessionNumber), deref(r.FilingURL), deref(r.EntityID), excerpt)
		},
	}
}

var satelliteTable = &rowTable{
	header: "| Name | NORAD | COSPAR | Operator | Country | Orbit | Perigee km | Apogee km | Incl deg | Object type | Status | Launched | Decayed | Entity | Also known as |\n" +
		"|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|\n",
	row: func(_ int, raw json.RawMessage) string {
		var r struct {
			Name            *string  `json:"name"`
			NoradCatID      *int     `json:"norad_cat_id"`
			CosparID        *string  `json:"cospar_id"`
			OperatorName    *string  `json:"operator_name"`
			OperatorCountry *string  `json:"operator_country"`
			OrbitClass      *string  `json:"orbit_class"`
			PerigeeKM       *float64 `json:"perigee_km"`
			ApogeeKM        *float64 `json:"apogee_km"`
			InclinationDeg  *float64 `json:"inclination_deg"`
			ObjectType      *string  `json:"object_type"`
			OrbitalStatus   *string  `json:"orbital_status"`
			LaunchDate      *string  `json:"launch_date"`
			DecayDate       *string  `json:"decay_date"`
			EntityID        *string  `json:"entity_id"`
			AlternateNames  []string `json:"alternate_names"`
		}
		_ = json.Unmarshal(raw, &r)
		aka := "-"
		if len(r.AlternateNames) > 0 {
			aka = truncate(strings.Join(r.AlternateNames, "; "), 80)
		}
		return fmt.Sprintf("| %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |",
			deref(r.Name), derefInt(r.NoradCatID), deref(r.CosparID), deref(r.OperatorName), deref(r.OperatorCountry),
			deref(r.OrbitClass), derefFloat(r.PerigeeKM, 0), derefFloat(r.ApogeeKM, 0), derefFloat(r.InclinationDeg, 2),
			deref(r.ObjectType), deref(r.OrbitalStatus), deref(r.LaunchDate), deref(r.DecayDate), deref(r.EntityID), aka)
	},
}

var spectrumTable = &rowTable{
	header: "| Low MHz | High MHz | Direction | Polarization | Emission | Agency | Source ID | Type | Filed | Applicant | Filing ID | Source | Read from |\n" +
		"|---|---|---|---|---|---|---|---|---|---|---|---|---|\n",
	row: func(_ int, raw json.RawMessage) string {
		var r struct {
			FreqLowMHz   *float64       `json:"frequency_low_mhz"`
			FreqHighMHz  *float64       `json:"frequency_high_mhz"`
			Direction    *string        `json:"direction"`
			Polarization *string        `json:"polarization"`
			Emission     *string        `json:"emission"`
			FilingID     *string        `json:"filing_id"`
			SourceAgency *string        `json:"source_agency"`
			SourceID     *string        `json:"source_id"`
			FilingType   *string        `json:"filing_type"`
			FiledDate    *string        `json:"filed_date"`
			Applicant    *string        `json:"applicant"`
			Source       *string        `json:"source"`
			Passage      *sourcePassage `json:"source_passage"`
		}
		_ = json.Unmarshal(raw, &r)
		return fmt.Sprintf("| %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |",
			derefFloat(r.FreqLowMHz, -1), derefFloat(r.FreqHighMHz, -1), deref(r.Direction),
			deref(r.Polarization), deref(r.Emission), deref(r.SourceAgency), deref(r.SourceID),
			deref(r.FilingType), deref(r.FiledDate), deref(r.Applicant), deref(r.FilingID), deref(r.Source), passageCell(r.Passage))
	},
}

var groundStationTable = &rowTable{
	header: "| Source | Station | Operator | Location | Lat | Lon | Distance km | Bands | Antenna m | Entity | Read from |\n" +
		"|---|---|---|---|---|---|---|---|---|---|---|\n",
	row: func(_ int, raw json.RawMessage) string {
		var r struct {
			Source           *string        `json:"source"`
			StationName      *string        `json:"station_name"`
			Operator         *string        `json:"operator"`
			EntityID         *string        `json:"entity_id"`
			City             string         `json:"city"`
			State            string         `json:"state"`
			Latitude         *float64       `json:"latitude"`
			Longitude        *float64       `json:"longitude"`
			AntennaDiameterM *float64       `json:"antenna_diameter_m"`
			FrequencyBands   []string       `json:"frequency_bands"`
			DistanceKM       *float64       `json:"distance_km"`
			Passage          *sourcePassage `json:"source_passage"`
		}
		_ = json.Unmarshal(raw, &r)
		loc := strings.Trim(r.City+", "+r.State, ", ")
		if loc == "" {
			loc = "-"
		}
		bands := strings.Join(r.FrequencyBands, ",")
		if bands == "" {
			bands = "-"
		}
		return fmt.Sprintf("| %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |",
			deref(r.Source), deref(r.StationName), deref(r.Operator), mdCell(loc),
			derefFloat(r.Latitude, 4), derefFloat(r.Longitude, 4), derefFloat(r.DistanceKM, 1),
			mdCell(bands), derefFloat(r.AntennaDiameterM, 1), deref(r.EntityID), passageCell(r.Passage))
	},
}

var spaceStationTable = &rowTable{
	header: "| Call sign | System | Operator | Licensing admin | Orbit | Orbital location | Frequencies | Launched | Granted | Foreign | US market access | Entity |\n" +
		"|---|---|---|---|---|---|---|---|---|---|---|---|\n",
	row: func(_ int, raw json.RawMessage) string {
		var r struct {
			CallSign        string  `json:"call_sign"`
			SystemName      string  `json:"system_name"`
			OperatorName    string  `json:"operator_name"`
			LicensingAdmin  *string `json:"licensing_admin"`
			OrbitalLocation *string `json:"orbital_location"`
			IsNGSO          bool    `json:"is_ngso"`
			Frequencies     *string `json:"frequencies"`
			LaunchDate      *string `json:"launch_date"`
			Granted         bool    `json:"granted"`
			Foreign         bool    `json:"foreign"`
			USMarketAccess  bool    `json:"us_market_access"`
			EntityID        *string `json:"entity_id"`
		}
		_ = json.Unmarshal(raw, &r)
		orbit := "GSO"
		if r.IsNGSO {
			orbit = "NGSO"
		}
		yesNo := func(b bool) string {
			if b {
				return "yes"
			}
			return "no"
		}
		return fmt.Sprintf("| %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |",
			mdCell(r.CallSign), mdCell(r.SystemName), mdCell(r.OperatorName), deref(r.LicensingAdmin), orbit,
			deref(r.OrbitalLocation), deref(r.Frequencies), deref(r.LaunchDate),
			yesNo(r.Granted), yesNo(r.Foreign), yesNo(r.USMarketAccess), deref(r.EntityID))
	},
}

// --- Formatting functions ---

func formatFilingList(data json.RawMessage) string {
	var env listEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return "Error parsing response: " + err.Error()
	}
	var items []filingListItem
	if err := json.Unmarshal(env.Data, &items); err != nil {
		return "Error parsing filings: " + err.Error()
	}

	var b strings.Builder
	p := env.Pagination
	if p.Total > 0 {
		fmt.Fprintf(&b, "Found %d filings (page %d of %d)\n\n", p.Total, p.Page, p.TotalPages)
	} else {
		fmt.Fprintf(&b, "Filings (page %d)\n\n", p.Page)
	}

	if len(items) == 0 {
		b.WriteString("No filings match the search criteria.\n")
		return b.String()
	}

	b.WriteString("| # | ID | Agency | Source ID | Type | Title | Filed | In use | Applicant |\n")
	b.WriteString("|---|----|--------|-----------|------|-------|-------|--------|-----------|\n")
	for i, f := range items {
		num := (p.Page-1)*p.PerPage + i + 1
		fmt.Fprintf(&b, "| %d | %s | %s | %s | %s | %s | %s | %s | %s |\n",
			num, f.ID, f.SourceAgency, mdCell(f.SourceID), f.FilingType, truncate(deref(f.Title), 60),
			deref(f.FiledDate), deref(f.BIUDate), deref(f.ApplicantName))
	}
	b.WriteString("\n_Source: Orbit Sentinel database. Only cite facts shown above._\n")
	return b.String()
}

func formatFiling(data json.RawMessage) string {
	var f filingDetail
	if err := json.Unmarshal(data, &f); err != nil {
		return "Error parsing filing: " + err.Error()
	}

	var b strings.Builder

	title := f.SourceID
	if f.Title != nil {
		title = *f.Title
	}
	fmt.Fprintf(&b, "# Filing: %s\n\n", title)
	fmt.Fprintf(&b, "**Agency:** %s | **Type:** %s | **Status:** %s\n", f.SourceAgency, f.FilingType, f.Status)
	fmt.Fprintf(&b, "**Source ID:** %s | **Filed:** %s\n", f.SourceID, deref(f.FiledDate))

	if f.EffectiveDate != nil || f.ExpirationDate != nil {
		fmt.Fprintf(&b, "**Effective:** %s | **Expires:** %s\n", deref(f.EffectiveDate), deref(f.ExpirationDate))
	}
	if f.DocketNumber != nil || f.CallSign != nil {
		fmt.Fprintf(&b, "**Docket:** %s | **Call Sign:** %s\n", deref(f.DocketNumber), deref(f.CallSign))
	}
	if f.SourceURL != nil {
		fmt.Fprintf(&b, "**Source:** %s\n", *f.SourceURL)
	}
	if f.Applicant != nil {
		fmt.Fprintf(&b, "\n## Applicant\n%s (%s, %s)\n",
			f.Applicant.CanonicalName, deref(f.Applicant.EntityType), deref(f.Applicant.Country))
	}

	if f.Summary != nil && *f.Summary != "" {
		b.WriteString("\n## Summary\n")
		if f.SummaryLabel != nil && *f.SummaryLabel != "" {
			fmt.Fprintf(&b, "_%s._\n\n", strings.TrimSuffix(*f.SummaryLabel, "."))
		}
		fmt.Fprintf(&b, "%s\n", *f.Summary)
	}

	if len(f.SpectrumData) > 0 {
		b.WriteString("\n## Spectrum Data\n")
		b.WriteString("| Low (MHz) | High (MHz) | Direction | Polarization | Emission | Source | Read from |\n")
		b.WriteString("|-----------|------------|-----------|--------------|----------|--------|-----------|\n")
		for _, s := range f.SpectrumData {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s |\n",
				derefFloat(s.FrequencyLow, -1), derefFloat(s.FrequencyHigh, -1),
				deref(s.Direction), mdCell(deref(s.Polarization)), mdCell(deref(s.Emission)), deref(s.Source), passageCell(s.SourcePassage))
		}
	}

	if len(f.OrbitalParams) > 0 {
		b.WriteString("\n## Orbital Parameters\n")
		b.WriteString("| Type | Altitude (km) | Incl. (deg) | Ecc. | Planned Sats | Constellation | Plane | Confidence |\n")
		b.WriteString("|------|---------------|-------------|------|--------------|---------------|-------|------------|\n")
		for _, o := range f.OrbitalParams {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s | %s |\n",
				deref(o.OrbitType), derefFloat(o.AltitudeKm, 0), derefFloat(o.InclinationDeg, 1),
				derefFloat(o.Eccentricity, 4), derefInt(o.NumSatsPlanned), deref(o.ConstellationName),
				deref(o.OrbitalPlane), deref(o.Confidence))
		}
	}

	if len(f.GroundStations) > 0 {
		b.WriteString("\n## Ground Stations\n")
		b.WriteString("| Name | Latitude | Longitude | Largest antenna (m) | Source | Read from |\n")
		b.WriteString("|------|----------|-----------|---------------------|--------|-----------|\n")
		for _, g := range f.GroundStations {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n",
				mdCell(deref(g.StationName)), derefFloat(g.Latitude, 6), derefFloat(g.Longitude, 6),
				derefFloat(g.AntennaDiameter, 1), deref(g.Source), passageCell(g.SourcePassage))
		}
	}
	if len(f.SpectrumData) > 0 || len(f.GroundStations) > 0 {
		b.WriteString("\n_Spectrum and sites are the FCC's own record of this filing: the ICFS Schedule B, each row with where it was read; the IBFS import (to June 2025) only where ICFS has none._\n")
	}
	writeAuthorizations(&b, f.Authorizations)

	if len(f.Signals) > 0 {
		b.WriteString("\n## Signals\n")
		b.WriteString("| Type | Severity | Confidence | Description |\n")
		b.WriteString("|------|----------|------------|-------------|\n")
		for _, s := range f.Signals {
			conf := "-"
			if s.Confidence != nil {
				conf = strconv.FormatFloat(*s.Confidence, 'f', 2, 64)
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s |\n",
				s.SignalType, deref(s.Severity), conf, truncate(deref(s.Description), 80))
		}
	}

	if len(f.RelatedFilings) > 0 {
		b.WriteString("\n## Related Filings\n")
		b.WriteString("| ID | Source ID | Relationship | Direction | Title |\n")
		b.WriteString("|----|-----------|--------------|-----------|-------|\n")
		showRelated := f.RelatedFilings
		if len(showRelated) > 10 {
			showRelated = showRelated[:10]
		}
		for _, r := range showRelated {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n",
				r.ID, r.SourceID, r.RelationshipType, r.Direction, truncate(deref(r.Title), 60))
		}
		if len(f.RelatedFilings) > 10 {
			fmt.Fprintf(&b, "\n... and %d more related filings\n", len(f.RelatedFilings)-10)
		}
	}

	if len(f.Attachments) > 0 {
		b.WriteString("\n## Attachments\n")
		b.WriteString("| Filename | Type | Size | Pages | Stored |\n")
		b.WriteString("|----------|------|------|-------|--------|\n")
		showAttach := f.Attachments
		if len(showAttach) > 10 {
			showAttach = showAttach[:10]
		}
		for _, a := range showAttach {
			storedStr := "No"
			if a.Stored {
				storedStr = "Yes"
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n",
				truncate(a.Filename, 50), a.ContentType, fmtBytes(a.FileSize), derefInt(a.PageCount), storedStr)
		}
		if len(f.Attachments) > 10 {
			fmt.Fprintf(&b, "\n... and %d more attachments\n", len(f.Attachments)-10)
		}
	}

	if len(f.Events) > 0 {
		b.WriteString("\n## Timeline\n")
		b.WriteString("| Date | Event | Details |\n")
		b.WriteString("|------|-------|---------|\n")
		showEvents := f.Events
		if len(showEvents) > 10 {
			showEvents = showEvents[:10]
		}
		for _, e := range showEvents {
			detail := deref(e.Description)
			if e.OldStatus != nil && e.NewStatus != nil {
				detail = fmt.Sprintf("%s -> %s", *e.OldStatus, *e.NewStatus)
			} else if e.NewStatus != nil {
				detail = "-> " + *e.NewStatus
			}
			fmt.Fprintf(&b, "| %s | %s | %s |\n", deref(e.EventDate), e.EventType, detail)
		}
		if len(f.Events) > 10 {
			fmt.Fprintf(&b, "\n... and %d more events\n", len(f.Events)-10)
		}
	}

	b.WriteString("\n---\n_Source: Orbit Sentinel database. Verify claims against the source document URL above when available._\n")

	return b.String()
}

func formatSemanticResults(data json.RawMessage) string {
	var resp semanticSearchResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return "Error parsing results: " + err.Error()
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Semantic search results (%d matches, %d chunks searched, model: %s)\n\n",
		len(resp.Results), resp.TotalChunksSearched, resp.QueryEmbeddingModel)

	if len(resp.Results) == 0 {
		b.WriteString("No results found above the similarity threshold.\n")
		return b.String()
	}

	for i, r := range resp.Results {
		fmt.Fprintf(&b, "### %d. %s (similarity: %.3f)\n", i+1, truncate(deref(r.Title), 70), r.Similarity)
		fmt.Fprintf(&b, "**Agency:** %s | **Source ID:** %s | **Filed:** %s | **Applicant:** %s\n",
			r.Agency, r.SourceID, deref(r.FiledDate), deref(r.ApplicantName))
		fmt.Fprintf(&b, "**Filing ID:** %s\n", r.FilingID)
		fmt.Fprintf(&b, "\n> %s\n\n", truncate(strings.Join(strings.Fields(r.MatchedChunk), " "), 1000))
	}
	b.WriteString("_Source: Orbit Sentinel database. Only cite facts shown above._\n")
	return b.String()
}

func formatEntityList(data json.RawMessage) string {
	var env listEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return "Error parsing response: " + err.Error()
	}
	var items []entityListItem
	if err := json.Unmarshal(env.Data, &items); err != nil {
		return "Error parsing entities: " + err.Error()
	}

	var b strings.Builder
	p := env.Pagination
	if p.Total > 0 {
		fmt.Fprintf(&b, "Found %d entities (page %d of %d)\n\n", p.Total, p.Page, p.TotalPages)
	} else {
		fmt.Fprintf(&b, "Entities (page %d)\n\n", p.Page)
	}

	if len(items) == 0 {
		b.WriteString("No entities match the search criteria.\n")
		return b.String()
	}

	b.WriteString("| # | ID | Name | Type | Country | FRN | Filings |\n")
	b.WriteString("|---|----|------|------|---------|-----|---------|\n")
	for i, e := range items {
		num := (p.Page-1)*p.PerPage + i + 1
		fmt.Fprintf(&b, "| %d | %s | %s | %s | %s | %s | %d |\n",
			num, e.ID, mdCell(e.CanonicalName), deref(e.EntityType), deref(e.Country), deref(e.FCCFRN), e.FilingCount)
	}
	b.WriteString("\n_Source: Orbit Sentinel database. Only cite facts shown above._\n")
	return b.String()
}

func formatEntity(data json.RawMessage) string {
	var e entityProfile
	if err := json.Unmarshal(data, &e); err != nil {
		return "Error parsing entity: " + err.Error()
	}

	var b strings.Builder

	fmt.Fprintf(&b, "# Entity: %s\n\n", e.CanonicalName)
	fmt.Fprintf(&b, "**Type:** %s | **Country:** %s\n", deref(e.EntityType), deref(e.Country))

	ids := []string{}
	if e.CoresFRN != nil {
		ids = append(ids, "CORES FRN: "+*e.CoresFRN)
	}
	if e.FCCFRN != nil {
		ids = append(ids, "IBFS FRN: "+*e.FCCFRN)
	}
	if e.SECCIK != nil {
		ids = append(ids, "SEC CIK: "+*e.SECCIK)
	}
	if e.Website != nil {
		ids = append(ids, "Web: "+*e.Website)
	}
	if len(ids) > 0 {
		fmt.Fprintf(&b, "**Identifiers:** %s\n", strings.Join(ids, " | "))
	}

	fmt.Fprintf(&b, "**Total Filings:** %d", e.FilingCount)
	if e.EarliestFiling != nil && e.LatestFiling != nil {
		fmt.Fprintf(&b, " | **Active:** %s to %s", *e.EarliestFiling, *e.LatestFiling)
	}
	b.WriteString("\n")

	if len(e.FilingStats) > 0 {
		b.WriteString("\n## Filing Breakdown\n")
		b.WriteString("| Agency | Count |\n")
		b.WriteString("|--------|-------|\n")
		for _, agency := range slices.Sorted(maps.Keys(e.FilingStats)) {
			fmt.Fprintf(&b, "| %s | %d |\n", mdCell(agency), e.FilingStats[agency])
		}
	}

	if len(e.Aliases) > 0 {
		b.WriteString("\n## Also Known As\n")
		for _, a := range e.Aliases {
			fmt.Fprintf(&b, "- %s\n", a)
		}
	}

	if len(e.RelatedEntities) > 0 {
		b.WriteString("\n## Related Entities\n")
		b.WriteString("| ID | Name | Type | Country | Shared Dockets |\n")
		b.WriteString("|----|------|------|---------|----------------|\n")
		showRelated := e.RelatedEntities
		if len(showRelated) > 10 {
			showRelated = showRelated[:10]
		}
		for _, r := range showRelated {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %d |\n",
				r.ID, mdCell(r.CanonicalName), deref(r.EntityType), deref(r.Country), r.SharedDockets)
		}
	}

	if len(e.Satellites) > 0 {
		b.WriteString("\n## Satellites\n")
		b.WriteString("| Name | NORAD ID | COSPAR | Orbit | Status |\n")
		b.WriteString("|------|----------|--------|-------|--------|\n")
		for _, s := range e.Satellites {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n",
				mdCell(s.Name), derefInt(s.NORADCatID), deref(s.COSPARID), deref(s.OrbitClass), deref(s.OrbitalStatus))
		}
	}

	if len(e.EntityLinks) > 0 {
		b.WriteString("\n## Corporate Family & Relationships\n")
		b.WriteString("Relationships identified through entity resolution and manual corporate structure analysis.\n\n")
		b.WriteString("| Name | Link Type | Confidence |\n")
		b.WriteString("|------|-----------|------------|\n")
		for _, l := range e.EntityLinks {
			fmt.Fprintf(&b, "| %s | %s | %s |\n",
				mdCell(l.CanonicalName), l.LinkType, deref(l.Confidence))
		}
	}

	if len(e.Dockets) > 0 {
		b.WriteString("\n## Dockets\n")
		b.WriteString("| Docket Number | Filings |\n")
		b.WriteString("|---------------|---------|\n")
		for _, d := range e.Dockets {
			fmt.Fprintf(&b, "| %s | %d |\n", d.DocketNumber, d.FilingCount)
		}
	}

	if e.InsuranceRisk != nil {
		ir := e.InsuranceRisk
		b.WriteString("\n## Insurance & Risk\n")
		if ir.FAAMPL != nil {
			fmt.Fprintf(&b, "**FAA Total Liability:** $%s\n", formatUSD(ir.FAAMPL.TotalLiability))
			b.WriteString("| License | Vehicle | Preflight TPL | Flight TPL | Reentry TPL | Govt Property | Effective | Expires |\n")
			b.WriteString("|---------|---------|---------------|------------|-------------|---------------|-----------|----------|\n")
			for _, l := range ir.FAAMPL.Licenses {
				fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s | %s |\n",
					l.LicenseNumber, mdCell(l.VehicleType),
					formatUSDPtr(l.PreflightTPL), formatUSDPtr(l.FlightTPL), formatUSDPtr(l.ReentryTPL), formatUSDPtr(l.GovtProperty),
					deref(l.EffectiveDate), deref(l.ExpirationDate))
			}
		}
		if ir.FCCBonds != nil {
			fmt.Fprintf(&b, "\n**FCC Surety Bonds:** %d events, total $%s\n",
				ir.FCCBonds.ActiveBonds, formatUSD(ir.FCCBonds.TotalBondValue))
		}
		if ir.AnomalyCount > 0 {
			fmt.Fprintf(&b, "**Spacecraft Anomalies:** %d historical events\n", ir.AnomalyCount)
		}
		if len(ir.LossHistory) > 0 {
			b.WriteString("\n### Loss History\n")
			b.WriteString("| Year | Operator | Vehicle | Mission | Amount |\n")
			b.WriteString("|------|----------|---------|---------|--------|\n")
			for _, lh := range ir.LossHistory {
				fmt.Fprintf(&b, "| %d | %s | %s | %s | %s |\n",
					lh.Year, mdCell(lh.Operator), mdCell(lh.Vehicle), mdCell(lh.Mission), formatUSDPtr(lh.AmountUSD))
			}
		}
	}

	if len(e.IndustryData) > 0 {
		b.WriteString("\n## Industry Data\n")
		b.WriteString("| Year | Domain | Type | Operator | Vehicle | Amount | Count |\n")
		b.WriteString("|------|--------|------|----------|---------|--------|-------|\n")
		for _, md := range e.IndustryData {
			op := md.Operator
			if op == "" {
				op = "-"
			}
			veh := md.Vehicle
			if veh == "" {
				veh = "-"
			}
			amt := "-"
			if md.AmountUSD != nil {
				amt = "$" + formatUSD(*md.AmountUSD)
			}
			cnt := "-"
			if md.Count != nil {
				cnt = fmt.Sprintf("%d", *md.Count)
			}
			fmt.Fprintf(&b, "| %d | %s | %s | %s | %s | %s | %s |\n",
				md.Year, md.Domain, md.RecordType, mdCell(op), mdCell(veh), amt, cnt)
		}
	}

	if len(e.ScreeningMatches) > 0 {
		b.WriteString("\n## Sanctions Screening Matches\n")
		b.WriteString("| Name | Source List | Match Type | Similarity | Country | Programs |\n")
		b.WriteString("|------|------------|------------|------------|---------|----------|\n")
		for _, m := range e.ScreeningMatches {
			progs := "-"
			if len(m.Programs) > 0 {
				progs = strings.Join(m.Programs, ", ")
			}
			country := m.Country
			if country == "" {
				country = "-"
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %.2f | %s | %s |\n",
				mdCell(m.Name), mdCell(m.Source), m.MatchType, m.Similarity, country, mdCell(progs))
		}
	}

	b.WriteString("\n---\n_Source: Orbit Sentinel database. Verify claims against the source document URL above when available._\n")

	return b.String()
}

func formatUSD(v int64) string {
	if v == 0 {
		return "0"
	}
	s := fmt.Sprintf("%d", v)
	result := make([]byte, 0, len(s)+(len(s)-1)/3)
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			result = append(result, ',')
		}
		result = append(result, byte(c))
	}
	return string(result)
}

func formatUSDPtr(v *int64) string {
	if v == nil {
		return "-"
	}
	return "$" + formatUSD(*v)
}

func formatLaunchHistory(data json.RawMessage) string {
	var env struct {
		Data  []json.RawMessage `json:"data"`
		Total int               `json:"total"`
	}
	if err := json.Unmarshal(data, &env); err != nil {
		return "Error parsing launch history: " + err.Error()
	}

	if len(env.Data) == 0 {
		return "No launch operations found for this entity."
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Launch History (%d operations)\n\n", env.Total)
	b.WriteString("| Date | Vehicle | Site | Mission | Outcome | Launch Tag |\n")
	b.WriteString("|------|---------|------|---------|---------|------------|\n")

	for _, raw := range env.Data {
		var item struct {
			OperationDate string `json:"operation_date"`
			VehicleType   string `json:"vehicle_type"`
			LaunchSite    string `json:"launch_site"`
			MissionName   string `json:"mission_name"`
			Outcome       string `json:"outcome"`
			LaunchTag     string `json:"launch_tag"`
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			continue
		}
		tag := item.LaunchTag
		if tag == "" {
			tag = "-"
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n",
			item.OperationDate, mdCell(item.VehicleType), mdCell(item.LaunchSite),
			mdCell(item.MissionName), item.Outcome, mdCell(tag))
	}

	return b.String()
}

func formatStatus(data json.RawMessage) string {
	var s statusResponse
	if err := json.Unmarshal(data, &s); err != nil {
		return "Error parsing status: " + err.Error()
	}

	var b strings.Builder

	fmt.Fprintf(&b, "# System Status: %s\n\n", strings.ToUpper(s.Status))

	db := s.Database
	connected := "No"
	if db.Connected {
		connected = "Yes"
	}
	b.WriteString("## Database\n")
	fmt.Fprintf(&b, "- Connected: %s\n", connected)
	fmt.Fprintf(&b, "- Connections: %d / %d\n", db.ActiveConnections, db.TotalConnections)
	fmt.Fprintf(&b, "- Size: %s\n", db.DatabaseSize)

	p := s.Pipeline
	b.WriteString("\n## Pipeline\n")
	b.WriteString("| Status | Count |\n")
	b.WriteString("|--------|-------|\n")
	fmt.Fprintf(&b, "| Pending | %d |\n", p.Pending)
	fmt.Fprintf(&b, "| Processing | %d |\n", p.Processing)
	fmt.Fprintf(&b, "| Completed | %d |\n", p.Completed)
	fmt.Fprintf(&b, "| Failed | %d |\n", p.Failed)

	if len(s.Sources) > 0 {
		b.WriteString("\n## Source Health\n")
		b.WriteString("| Agency | Last Crawl | Documents | New |\n")
		b.WriteString("|--------|------------|-----------|-----|\n")
		for _, src := range s.Sources {
			fmt.Fprintf(&b, "| %s | %s | %d | %d |\n",
				src.Agency, src.LastCrawl, src.DocsFound, src.DocsNew)
		}
	}

	return b.String()
}

func formatResearch(res *ResearchResult) string {
	var b strings.Builder

	b.WriteString("# Research Results\n\n")

	// Leg status, always emitted, as JSON so a caller can act on it rather
	// than parse prose. `research` fans out to three independent searches and
	// one of them failing must not look like the whole tool failing, nor like
	// a clean empty result — a reader that cannot tell those apart will
	// report "no matching data found" for data that was never searched.
	if legs := res.Failed(); len(legs) > 0 {
		status, err := json.Marshal(legs)
		if err == nil {
			b.WriteString("**Incomplete results — these searches did not run:**\n\n")
			b.WriteString("```json\n" + string(status) + "\n```\n\n")
			b.WriteString("The sections below are what the remaining searches returned. " +
				"Do not describe a topic as absent from the database on the strength of a failed leg.\n\n")
		}
	}

	// Filings section
	if res.Filings != nil {
		b.WriteString("## Relevant Filings\n")
		b.WriteString(formatFilingList(res.Filings))
		b.WriteString("\n")
	}

	// Entities section
	if res.Entities != nil {
		b.WriteString("## Related Entities\n")
		b.WriteString(formatEntityList(res.Entities))
		b.WriteString("\n")
	}

	// Semantic section
	if res.Semantic != nil {
		b.WriteString("## Semantic Matches\n")
		b.WriteString(formatSemanticResults(res.Semantic))
	}

	b.WriteString("\n---\n")
	b.WriteString("**DATA PROVENANCE:** All results above come from the Orbit Sentinel database.\n")
	b.WriteString("Sources indexed: FCC (IBFS satellite/earth-station licensing, ECFS proceedings, EDOCS), ITU space network filings, UNOOSA registrations, FAA-AST launch filings.\n")
	b.WriteString("NOT indexed: FCC ELS (experimental licenses), FCC ULS (terrestrial licenses), NOAA CRSRA remote-sensing licenses, NTIA federal spectrum assignments, CORES FRN registry.\n")
	b.WriteString("IMPORTANT: Only state facts shown above. Do not add outside-knowledge facts about entities, filings, or designations — not even clearly labeled as such. If no results appear for a topic, say \"no matching data found in database\"; you may point to the authoritative external source for uncovered data (a bare pointer, no claims about its contents).\n")

	return b.String()
}

func formatTopFilers(data json.RawMessage) string {
	var resp topFilersResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return "Error parsing top filers: " + err.Error()
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Top Filers (%d unique filers)\n\n", resp.TotalCount)

	if resp.Filters.Agency != "" {
		fmt.Fprintf(&b, "**Agency:** %s", resp.Filters.Agency)
		if resp.Filters.FiledAfter != "" || resp.Filters.FiledBefore != "" {
			fmt.Fprintf(&b, " | **Period:** %s to %s", resp.Filters.FiledAfter, resp.Filters.FiledBefore)
		}
		b.WriteString("\n\n")
	}

	if len(resp.Filers) == 0 {
		b.WriteString("No filers found matching the criteria.\n")
		return b.String()
	}

	b.WriteString("| Rank | Entity | Filings |\n")
	b.WriteString("|------|--------|---------|\n")
	for _, f := range resp.Filers {
		fmt.Fprintf(&b, "| %d | %s | %d |\n", f.Rank, mdCell(f.CanonicalName), f.FilingCount)
	}
	b.WriteString("\n_Source: Orbit Sentinel database._\n")
	return b.String()
}

func formatFilingDistribution(data json.RawMessage) string {
	var resp filingDistributionResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return "Error parsing distribution: " + err.Error()
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Filing Distribution (%d total filings)\n\n", resp.TotalCount)

	if resp.Filters.Agency != "" {
		fmt.Fprintf(&b, "**Agency:** %s\n\n", resp.Filters.Agency)
	}

	if len(resp.Distribution) == 0 {
		b.WriteString("No filings found matching the criteria.\n")
		return b.String()
	}

	b.WriteString("| Type | Count | % |\n")
	b.WriteString("|------|-------|---|\n")
	for _, d := range resp.Distribution {
		fmt.Fprintf(&b, "| %s | %d | %.1f%% |\n", d.FilingType, d.Count, d.Percentage)
	}
	b.WriteString("\n_Source: Orbit Sentinel database._\n")
	return b.String()
}

func formatTrends(data json.RawMessage) string {
	var resp trendsResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return "Error parsing trends: " + err.Error()
	}

	var b strings.Builder
	b.WriteString("# Filing Trends\n\n")

	var header []string
	if resp.Filters.Agency != "" {
		header = append(header, "**Agency:** "+resp.Filters.Agency)
	}
	if resp.Filters.EntityID != "" {
		header = append(header, "**Entity:** "+resp.Filters.EntityID)
	}
	header = append(header, fmt.Sprintf("**%d periods of %d months**", resp.Filters.Periods, resp.Filters.PeriodMonths))
	b.WriteString(strings.Join(header, " | ") + "\n\n")

	b.WriteString("| Period | Filings | Delta | Change |\n")
	b.WriteString("|--------|---------|-------|--------|\n")
	for _, p := range resp.Periods {
		delta := "-"
		pctChange := "-"
		if p.Delta != nil {
			delta = fmt.Sprintf("%+d", *p.Delta)
		}
		if p.PctChange != nil {
			pctChange = fmt.Sprintf("%+.1f%%", *p.PctChange)
		}
		fmt.Fprintf(&b, "| %s to %s | %d | %s | %s |\n",
			p.PeriodStart, p.PeriodEnd, p.FilingCount, delta, pctChange)
	}

	if len(resp.TopMovers) > 0 {
		b.WriteString("\n## Top Movers\n")
		b.WriteString("| Entity | Current | Previous | Delta | Change |\n")
		b.WriteString("|--------|---------|----------|-------|--------|\n")
		for _, m := range resp.TopMovers {
			pctChange := "-"
			if m.PctChange != nil {
				pctChange = fmt.Sprintf("%+.1f%%", *m.PctChange)
			}
			fmt.Fprintf(&b, "| %s | %d | %d | %+d | %s |\n",
				mdCell(m.CanonicalName), m.CurrentCount, m.PreviousCount, m.Delta, pctChange)
		}
	}

	b.WriteString("\n_Source: Orbit Sentinel database._\n")
	return b.String()
}

// --- Helpers ---

// textResult is a tool's text, cut to maxToolOutputBytes whatever formatter
// made it.
func textResult(text string) *mcp.CallToolResult {
	if len(text) > maxToolOutputBytes {
		const note = "\n\n_Output truncated at the size limit; narrow the query._\n"
		text = text[:runeCut(text, maxToolOutputBytes-len(note))] + note
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: text},
		},
	}
}

// errorResult is a failed tool call: the same text as before, flagged so a
// client can tell it from data instead of quoting "Error: …" as an answer (B-25).
func errorResult(text string) *mcp.CallToolResult {
	r := textResult(text)
	r.IsError = true
	return r
}

func deref(s *string) string {
	if s == nil {
		return "-"
	}
	return mdCell(*s)
}

func derefInt(n *int) string {
	if n == nil {
		return "-"
	}
	return strconv.Itoa(*n)
}

func derefFloat(f *float64, prec int) string {
	if f == nil {
		return "-"
	}
	return strconv.FormatFloat(*f, 'f', prec, 64)
}

// mdCell makes DB text safe to interpolate into a Markdown table cell: line
// breaks become spaces and pipes are escaped. Applying it twice is a no-op, so
// values that pass through both deref and truncate stay singly escaped.
//
// A pipe counts as already escaped only when an odd number of backslashes
// precedes it; an even number (including a "\\" that renders as one literal
// backslash) leaves the pipe bare and needing an escape. Text that genuinely
// contains one literal backslash before a pipe is indistinguishable from
// pre-escaped input and is left alone.
func mdCell(s string) string {
	if !strings.ContainsAny(s, "|\n\r\t") {
		return s
	}
	s = mdCellBreaks.Replace(s)
	if !strings.Contains(s, "|") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	// Byte-wise is safe here: UTF-8 continuation bytes never collide with the
	// ASCII bytes being matched, and every other byte is copied verbatim.
	backslashes := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '|' && backslashes%2 == 0 {
			b.WriteByte('\\')
		}
		b.WriteByte(c)
		if c == '\\' {
			backslashes++
		} else {
			backslashes = 0
		}
	}
	return b.String()
}

var mdCellBreaks = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\t", " ")

// runeCut returns the largest index at or below n that starts a rune, so a cut
// there never splits a multi-byte character.
func runeCut(s string, n int) int {
	if n <= 0 {
		return 0
	}
	if n >= len(s) {
		return len(s)
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return n
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return mdCell(s)
	}
	if maxLen < 3 {
		return mdCell(s[:runeCut(s, maxLen)])
	}
	// A trailing backslash would escape the ellipsis that follows it.
	return mdCell(strings.TrimRight(s[:runeCut(s, maxLen-3)], "\\")) + "..."
}

// usdOrUnknown renders a nullable dollar figure. A missing value gets the
// caller's words for absence, never "$0" — the same reason the FAA TPL table
// below prints "N/A" rather than zeroing a figure it does not have.
//
// Distinct from formatUSDPtr, which takes *int64 and always says "-": here the
// words matter. A bond column has to distinguish "no document states an amount"
// from "the bond was released and is now zero", and both appear in the same
// table. Keeps the bond table's existing "$%.0f" so this change is about the
// null semantics and not about reformatting every figure.
func usdOrUnknown(v *float64, absent string) string {
	if v == nil {
		return absent
	}
	return fmt.Sprintf("$%.0f", *v)
}

func formatBondPortfolio(summary json.RawMessage, summaryErr error, portfolio json.RawMessage, portfolioErr error, faaData json.RawMessage) string {
	var b strings.Builder

	// Summary section
	if summaryErr == nil && summary != nil {
		// DocumentedBonds and TotalComputedBondUSD are pointers because they do
		// not exist before the API release that split observed bonds from
		// computed ones. Absent and zero have to stay distinguishable, or this
		// renderer reports "0 documented bonds" against an older API.
		var s struct {
			TotalOperators       int      `json:"total_operators"`
			ActiveBonds          int      `json:"active_bonds"`
			ReleasedBonds        int      `json:"released_bonds"`
			TotalActiveBondUSD   float64  `json:"total_active_bond_usd"`
			NGSOActiveBondUSD    float64  `json:"ngso_active_bond_usd"`
			GSOActiveBondUSD     float64  `json:"gso_active_bond_usd"`
			DocumentedBonds      *int     `json:"documented_bonds"`
			TotalComputedBondUSD *float64 `json:"total_computed_bond_usd"`
			TotalEvents          int      `json:"total_events"`
		}
		if err := json.Unmarshal(summary, &s); err == nil {
			b.WriteString("# FCC Surety Bond Portfolio Summary\n\n")
			fmt.Fprintf(&b, "- **Total Operators:** %d (%d active, %d released)\n", s.TotalOperators, s.ActiveBonds, s.ReleasedBonds)
			if s.DocumentedBonds != nil {
				// The totals cover only the authorizations whose bond an FCC
				// document states. Publishing the sum without that denominator
				// invites reading it as the industry's whole exposure.
				fmt.Fprintf(&b, "- **Posted Bonds (from FCC documents):** $%.0f across %d of %d authorizations\n",
					s.TotalActiveBondUSD, *s.DocumentedBonds, s.TotalOperators)
				fmt.Fprintf(&b, "- **NGSO:** $%.0f | **GSO:** $%.0f\n", s.NGSOActiveBondUSD, s.GSOActiveBondUSD)
				if s.TotalComputedBondUSD != nil {
					fmt.Fprintf(&b, "- **47 CFR 25.165 computed liability:** $%.0f — our own arithmetic, not bonds anyone has posted\n", *s.TotalComputedBondUSD)
				}
			} else {
				fmt.Fprintf(&b, "- **Total Active Bond Exposure:** $%.0f\n", s.TotalActiveBondUSD)
				fmt.Fprintf(&b, "- **NGSO:** $%.0f | **GSO:** $%.0f\n", s.NGSOActiveBondUSD, s.GSOActiveBondUSD)
			}
			fmt.Fprintf(&b, "- **Bond Events:** %d\n\n", s.TotalEvents)
		}
	}

	// Portfolio table
	if portfolioErr == nil && portfolio != nil {
		var env struct {
			Data       json.RawMessage `json:"data"`
			Pagination paginationData  `json:"pagination"`
		}
		if err := json.Unmarshal(portfolio, &env); err == nil {
			// Every dollar field is a pointer. The API now returns null where no
			// FCC document states an amount, and a plain float64 decodes null
			// to 0 — which would print "$0" and tell the reader the operator has
			// no bond obligation. That is a stronger false claim than the
			// fabricated figure this change exists to remove: a wrong number at
			// least implies an obligation exists, while "$0" denies one.
			var items []struct {
				OperatorName       string   `json:"operator_name"`
				SystemName         string   `json:"system_name"`
				CallSign           string   `json:"call_sign"`
				OrbitType          string   `json:"orbit_type"`
				ActiveBondUSD      *float64 `json:"active_bond_usd"`
				ObservedBondSource *string  `json:"observed_bond_source"`
				ComputedBondUSD    *float64 `json:"computed_bond_usd"`
				TheoreticalBondUSD *float64 `json:"theoretical_bond_usd"`
				BondReleased       bool     `json:"bond_released"`
				DaysSince          *int     `json:"days_since_authorization"`
			}
			if err := json.Unmarshal(env.Data, &items); err == nil {
				p := env.Pagination
				fmt.Fprintf(&b, "## Bond Portfolio (page %d of %d, %d total)\n\n", p.Page, p.TotalPages, p.Total)
				if len(items) > 0 {
					b.WriteString("| Operator | System | Call Sign | Orbit | Posted Bond | 25.165 Computed | Status |\n")
					b.WriteString("|----------|--------|-----------|-------|-------------|-----------------|--------|\n")
					for _, item := range items {
						status := "Active"
						if item.BondReleased {
							status = "Released"
						}
						// Fall back to theoretical_bond_usd so this renderer is
						// correct against an API release that has not split the
						// columns yet.
						computed := item.ComputedBondUSD
						if computed == nil {
							computed = item.TheoreticalBondUSD
						}
						fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s |\n",
							truncate(item.OperatorName, 30), truncate(item.SystemName, 20),
							item.CallSign, item.OrbitType,
							usdOrUnknown(item.ActiveBondUSD, "not documented"),
							usdOrUnknown(computed, "N/A"), status)
					}
				} else {
					b.WriteString("No bond portfolio entries match the criteria.\n")
				}
				b.WriteString("\n")
			}
		}
	}

	// FAA Financial Responsibility (if entity-specific)
	if faaData != nil {
		var env struct {
			Data       json.RawMessage `json:"data"`
			Pagination paginationData  `json:"pagination"`
		}
		if err := json.Unmarshal(faaData, &env); err == nil {
			var items []struct {
				Operator        string  `json:"operator"`
				LicenseNumber   string  `json:"license_number"`
				VehicleType     string  `json:"vehicle_type"`
				LaunchSite      string  `json:"launch_site"`
				PreflightTPLUSD *int64  `json:"preflight_tpl_usd"`
				FlightTPLUSD    *int64  `json:"flight_tpl_usd"`
				ReentryTPLUSD   *int64  `json:"reentry_tpl_usd"`
				GovtPropertyUSD *int64  `json:"govt_property_usd"`
				LicenseType     string  `json:"license_type"`
				EffectiveDate   *string `json:"effective_date"`
				ExpirationDate  *string `json:"expiration_date"`
			}
			if err := json.Unmarshal(env.Data, &items); err == nil && len(items) > 0 {
				usd := func(v *int64) string {
					if v == nil {
						return "N/A"
					}
					return fmt.Sprintf("$%d", *v)
				}
				b.WriteString("## FAA Financial Responsibility (TPL Coverage)\n\n")
				b.WriteString("| Operator | License | Type | Vehicle | Site | Preflight TPL | Flight TPL | Reentry TPL | Govt property | Effective | Expires |\n")
				b.WriteString("|---|---|---|---|---|---|---|---|---|---|---|\n")
				for _, item := range items {
					fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |\n",
						truncate(item.Operator, 25), item.LicenseNumber, mdCell(item.LicenseType), mdCell(item.VehicleType),
						truncate(item.LaunchSite, 20), usd(item.PreflightTPLUSD), usd(item.FlightTPLUSD),
						usd(item.ReentryTPLUSD), usd(item.GovtPropertyUSD), deref(item.EffectiveDate), deref(item.ExpirationDate))
				}
				b.WriteString("\n")
			}
		}
	}

	if b.Len() == 0 {
		return "No bond portfolio data available."
	}
	b.WriteString("_Source: Orbit Sentinel. Posted bonds are amounts stated in FCC documents; 25.165 computed figures are Orbit Sentinel's own arithmetic, not bonds anyone has posted. \"not documented\" means unknown, not zero. FAA TPL data as filed._\n")
	return b.String()
}

func fmtBytes(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/float64(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/float64(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

type positionSearchRow struct {
	FilingID              string   `json:"filing_id"`
	SourceID              string   `json:"source_id"`
	Title                 *string  `json:"title"`
	FiledDate             *string  `json:"filed_date"`
	DocketNumber          *string  `json:"docket_number"`
	Applicant             *string  `json:"applicant"`
	OverallStance         *string  `json:"overall_stance"`
	Tone                  *string  `json:"tone"`
	PrimaryRecommendation *string  `json:"primary_recommendation"`
	ArgumentType          *string  `json:"argument_type"`
	Position              *string  `json:"position"`
	ArgumentText          string   `json:"argument_text"`
	Target                *string  `json:"target"`
	TargetParty           *string  `json:"target_party"`
	SourcePage            *int     `json:"source_page"`
	Confidence            *float64 `json:"confidence"`
}

// writeAuthorizations lists the licence and grant documents published for
// the filing: what each authorizes, with where it was read; up to twelve
// conditions, each cut at 600 characters (a condition can hold a 16,000
// character table of sites; the API has the full text). Contact details are
// never there: the API does not hold them.
func writeAuthorizations(b *strings.Builder, items []authorizationItem) {
	if len(items) == 0 {
		return
	}
	b.WriteString("\n## Authorizations (licence and grant documents)\n")
	for _, a := range items {
		head := a.DocumentKind
		if a.FileNumber != nil {
			head += " " + *a.FileNumber
		}
		fmt.Fprintf(b, "\n**%s**", head)
		term := ""
		switch {
		case a.TermBegin != nil && a.TermEnd != nil:
			term = *a.TermBegin + " to " + *a.TermEnd
		case a.TermBegin != nil:
			term = "from " + *a.TermBegin
		case a.TermEnd != nil:
			term = "to " + *a.TermEnd
		}
		var parts []string
		for _, p := range []struct{ label, v string }{{"licensee", deref(a.Licensee)}, {"call sign", deref(a.CallSign)},
			{"type", deref(a.AuthorizationType)}, {"disposition", deref(a.Disposition)}, {"granted", deref(a.GrantDate)},
			{"term", term}} {
			if p.v != "" && p.v != "-" {
				parts = append(parts, p.label+": "+p.v)
			}
		}
		if len(parts) > 0 {
			b.WriteString(" — " + strings.Join(parts, "; "))
		}
		fmt.Fprintf(b, "\nRead from: %s\n", passageCell(a.SourcePassage))
		if len(a.Frequencies) > 0 {
			b.WriteString("| Low (MHz) | High (MHz) | Direction | Emission bandwidth (MHz) | Read at |\n|---|---|---|---|---|\n")
			for _, q := range a.Frequencies {
				var bw []string
				for _, w := range q.EmissionBandwidthMHz {
					bw = append(bw, strconv.FormatFloat(w, 'f', -1, 64))
				}
				at := "-"
				if q.SourcePassage != nil {
					at = mdCell(q.SourcePassage.Locator)
				}
				fmt.Fprintf(b, "| %s | %s | %s | %s | %s |\n", strconv.FormatFloat(q.FreqLowMHz, 'f', -1, 64),
					strconv.FormatFloat(q.FreqHighMHz, 'f', -1, 64), deref(q.Direction), strings.Join(bw, ", "), at)
			}
		}
		for _, x := range a.Sites {
			fmt.Fprintf(b, "Site %s: %s, %s\n", deref(x.SiteID), derefFloat(x.Latitude, 6), derefFloat(x.Longitude, 6))
		}
		for i, c := range a.Conditions {
			if i == 12 {
				fmt.Fprintf(b, "... and %d more conditions\n", len(a.Conditions)-12)
				break
			}
			fmt.Fprintf(b, "%d. %s\n", c.Number, truncate(c.Text, 600))
		}
	}
}

// fccStation is an FCC call sign as it stood on a date (Orbit Sentinel B19,
// GET /api/v1/fcc-stations/{call_sign}). Status is in_force, not_in_force or
// unknown (the last grant ended on a date the FCC does not give).
type fccStation struct {
	CallSign       string                 `json:"call_sign"`
	StationType    string                 `json:"station_type"`
	AsOf           string                 `json:"as_of"`
	Status         string                 `json:"status"`
	Holder         *string                `json:"holder"`
	Authorizations []stationAuthorization `json:"authorizations"`
	TemporaryAuths []stationPeriod        `json:"special_temporary_authorities"`
	History        []stationPeriod        `json:"history"`
	Holders        []stationHolder        `json:"holders"`
	Note           string                 `json:"note"`
}

type stationPeriod struct {
	FileNumber    string         `json:"file_number"`
	FilingID      *string        `json:"filing_id"`
	Kind          string         `json:"kind"`
	ValidFrom     string         `json:"valid_from"`
	ValidTo       *string        `json:"valid_to"`
	TermEnd       *string        `json:"term_end"`
	EndReason     *string        `json:"end_reason"`
	EndedBy       *string        `json:"ended_by"`
	SourcePassage *sourcePassage `json:"source_passage"`
}

type stationAuthorization struct {
	stationPeriod
	Sites       []groundStationItem `json:"sites"`
	Frequencies []spectrumItem      `json:"frequencies"`
}

type stationHolder struct {
	Name      *string `json:"name"`
	ValidFrom *string `json:"valid_from"`
	ValidTo   *string `json:"valid_to"`
	EndedBy   *string `json:"ended_by"`
}

// Rows shown per authorization's sites and frequencies, and of the history;
// the rest are counted and left to get_filing_detail.
const (
	stationRowsPerAuthorization = 25
	stationHistoryRows          = 60
)

func formatFCCStation(data json.RawMessage) string {
	var st fccStation
	if err := json.Unmarshal(data, &st); err != nil {
		return "Error parsing FCC station: " + err.Error()
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# FCC call sign %s (%s) as of %s\n\n", st.CallSign, st.StationType, st.AsOf)
	holder := "-"
	if st.Status != "not_in_force" {
		holder = "not in the record"
		if st.Holder != nil {
			holder = mdCell(*st.Holder)
		}
	}
	fmt.Fprintf(&b, "**Status:** %s | **Holder:** %s\n", st.Status, holder)
	if st.Status == "unknown" {
		b.WriteString("_unknown: the last grant ended on a date the FCC's records do not give._\n")
	}

	if len(st.Authorizations) > 0 {
		b.WriteString("\n## Authorizations in force\n")
		for _, a := range st.Authorizations {
			fmt.Fprintf(&b, "\n**%s** (filing %s) — in force from %s", a.FileNumber, deref(a.FilingID), a.ValidFrom)
			if a.TermEnd != nil {
				fmt.Fprintf(&b, "; term ends %s", *a.TermEnd)
			}
			fmt.Fprintf(&b, "\nRead from: %s\n", passageCell(a.SourcePassage))
			if len(a.Sites) > 0 {
				b.WriteString("\n| Site | Latitude | Longitude | Largest antenna (m) | Read from |\n|------|----------|-----------|---------------------|-----------|\n")
				for _, g := range a.Sites[:min(len(a.Sites), stationRowsPerAuthorization)] {
					fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", deref(g.StationName), derefFloat(g.Latitude, 6), derefFloat(g.Longitude, 6),
						derefFloat(g.AntennaDiameter, 1), passageCell(g.SourcePassage))
				}
				if n := len(a.Sites) - stationRowsPerAuthorization; n > 0 {
					fmt.Fprintf(&b, "\n... and %d more sites: get_filing_detail %s\n", n, a.FileNumber)
				}
			}
			if len(a.Frequencies) > 0 {
				b.WriteString("\n| Low (MHz) | High (MHz) | Direction | Polarization | Emission | Read from |\n|-----------|------------|-----------|--------------|----------|-----------|\n")
				for _, s := range a.Frequencies[:min(len(a.Frequencies), stationRowsPerAuthorization)] {
					fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n", derefFloat(s.FrequencyLow, -1), derefFloat(s.FrequencyHigh, -1),
						deref(s.Direction), deref(s.Polarization), deref(s.Emission), passageCell(s.SourcePassage))
				}
				if n := len(a.Frequencies) - stationRowsPerAuthorization; n > 0 {
					fmt.Fprintf(&b, "\n... and %d more frequencies: get_filing_detail %s\n", n, a.FileNumber)
				}
			}
		}
	}

	if len(st.TemporaryAuths) > 0 {
		b.WriteString("\n## Special temporary authorities in force\n| File number | Filing ID | From | Term end |\n|-------------|-----------|------|----------|\n")
		for _, p := range st.TemporaryAuths {
			fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", mdCell(p.FileNumber), deref(p.FilingID), p.ValidFrom, deref(p.TermEnd))
		}
	}

	if len(st.History) > 0 {
		b.WriteString("\n## History of granted filings\n")
		rows := st.History
		if n := len(rows) - stationHistoryRows; n > 0 {
			fmt.Fprintf(&b, "_The %d earliest of %d are left out._\n", n, len(rows))
			rows = rows[n:]
		}
		b.WriteString("| File number | Kind | From | To | Term end | How it ended | Ended by | Filing ID |\n|-------------|------|------|----|----------|--------------|----------|-----------|\n")
		for _, p := range rows {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s | %s |\n", mdCell(p.FileNumber), p.Kind, p.ValidFrom, deref(p.ValidTo),
				deref(p.TermEnd), deref(p.EndReason), deref(p.EndedBy), deref(p.FilingID))
		}
		b.WriteString("_To '-': no end date in the record (still in force, or ended on a date the FCC does not give)._\n")
	}

	if len(st.Holders) > 0 {
		b.WriteString("\n## Holders (between completed assignments)\n| Holder | From | To | Ended by |\n|--------|------|----|----------|\n")
		for _, h := range st.Holders {
			name := "not in the record"
			if h.Name != nil {
				name = mdCell(*h.Name)
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", name, deref(h.ValidFrom), deref(h.ValidTo), deref(h.EndedBy))
		}
	}

	if st.Note != "" {
		fmt.Fprintf(&b, "\n_%s_\n", st.Note)
	}
	b.WriteString("\n_Source: FCC records as read by Orbit Sentinel. Only cite facts shown above._\n")
	return b.String()
}
