package sales

import (
	"encoding/csv"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"
)

// Import: companies and people from Apollo (its CSV exports, or records an
// agent built from the Apollo MCP), matched against what is on record. An
// import never overwrites: a match only fills the fields that are empty, so
// a hand correction survives the next export. A person Apollo places at
// another company is not moved — the move is a deliberate act (they become
// alumni, the history is kept) — the row says so instead.

// CompanyRecord is one company to import.
type CompanyRecord struct {
	Name     string `json:"name"`
	Domain   string `json:"domain,omitempty" jsonschema:"the website or bare domain"`
	LinkedIn string `json:"linkedin,omitempty"`
	ApolloID string `json:"apollo_id,omitempty"`
}

// PersonRecord is one person to import, with the company they work at.
type PersonRecord struct {
	Name     string        `json:"name"`
	Title    string        `json:"title,omitempty"`
	Email    string        `json:"email,omitempty"`
	LinkedIn string        `json:"linkedin,omitempty"`
	Location string        `json:"location,omitempty"`
	ApolloID string        `json:"apollo_id,omitempty"`
	Company  CompanyRecord `json:"company"`
}

// ImportRow says what an import does with one record.
type ImportRow struct {
	Action  string   `json:"action"` // create, update, skip
	Kind    string   `json:"kind"`   // company, person
	Name    string   `json:"name"`
	Company string   `json:"company,omitempty"`
	Changes []string `json:"changes,omitempty"`
	Reason  string   `json:"reason,omitempty"`
}

// ImportCounts counts companies and people.
type ImportCounts struct {
	Companies int `json:"companies"`
	People    int `json:"people"`
}

// ImportPlan is the outcome of an import: the rows to show and the records
// to write.
type ImportPlan struct {
	Format  string       `json:"format"` // people, companies
	Rows    []ImportRow  `json:"rows"`
	Created ImportCounts `json:"created"`
	Updated ImportCounts `json:"updated"`
	Skipped int          `json:"skipped"`
	// Companies and People are the files to write: new ones and changed ones.
	Companies []Company `json:"-"`
	People    []Person  `json:"-"`
}

// ErrUnknownCSV is a CSV whose header names neither people nor companies.
var ErrUnknownCSV = errors.New("the CSV has no column naming a person or a company")

// headerKey reduces a column title to its letters and digits, lower-cased:
// "Person Linkedin Url" and "person_linkedin_url" are one column.
func headerKey(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ParseCSV reads an Apollo export (people or companies) or any CSV with
// recognisable columns. It reports which of the two the file is.
func ParseCSV(data string) (format string, companies []CompanyRecord, people []PersonRecord, err error) {
	data = strings.TrimPrefix(data, "\ufeff")
	r := csv.NewReader(strings.NewReader(data))
	r.Comma = sniffDelimiter(data)
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	rows, err := r.ReadAll()
	if err != nil {
		return "", nil, nil, fmt.Errorf("read CSV: %w", err)
	}
	if len(rows) == 0 {
		return "", nil, nil, ErrUnknownCSV
	}
	col := map[string]int{}
	for i, h := range rows[0] {
		k := headerKey(h)
		if _, seen := col[k]; !seen {
			col[k] = i
		}
	}
	get := func(row []string, keys ...string) string {
		for _, k := range keys {
			if i, ok := col[k]; ok && i < len(row) {
				if v := strings.TrimSpace(row[i]); v != "" {
					return v
				}
			}
		}
		return ""
	}
	has := func(keys ...string) bool {
		for _, k := range keys {
			if _, ok := col[k]; ok {
				return true
			}
		}
		return false
	}
	companyOf := func(row []string, nameKeys ...string) CompanyRecord {
		return CompanyRecord{
			Name:     get(row, nameKeys...),
			Domain:   get(row, "website", "domain", "companydomain", "companywebsite", "companyurl"),
			LinkedIn: get(row, "companylinkedinurl", "companylinkedin"),
			ApolloID: get(row, "apolloaccountid", "accountid"),
		}
	}
	switch {
	case has("firstname", "lastname", "fullname", "personlinkedinurl", "title", "jobtitle", "apollocontactid"):
		format = "people"
		for _, row := range rows[1:] {
			name := get(row, "fullname", "name", "personname")
			if name == "" {
				name = strings.TrimSpace(get(row, "firstname") + " " + get(row, "lastname"))
			}
			loc := []string{}
			for _, k := range []string{"city", "state", "country"} {
				if v := get(row, k); v != "" {
					loc = append(loc, v)
				}
			}
			people = append(people, PersonRecord{
				Name:     name,
				Title:    get(row, "title", "jobtitle", "position"),
				Email:    get(row, "email", "workemail", "emailaddress"),
				LinkedIn: get(row, "personlinkedinurl", "linkedin", "linkedinurl", "linkedinprofile", "linkedinprofileurl"),
				Location: strings.Join(loc, ", "),
				ApolloID: get(row, "apollocontactid", "contactid"),
				Company:  companyOf(row, "company", "companyname", "organization", "organizationname", "account", "accountname"),
			})
		}
	case has("company", "companyname", "name", "organization", "accountname"):
		format = "companies"
		for _, row := range rows[1:] {
			companies = append(companies, companyOf(row, "company", "companyname", "name", "organization", "accountname"))
		}
	default:
		return "", nil, nil, ErrUnknownCSV
	}
	return format, companies, people, nil
}

// sniffDelimiter picks the separator of the header line: Apollo exports
// commas, a spreadsheet in some locales semicolons, hand-made research files
// tabs or pipes. The most frequent of them outside quotes wins; a comma when
// there is none.
func sniffDelimiter(data string) rune {
	header := data
	if i := strings.IndexAny(header, "\r\n"); i >= 0 {
		header = header[:i]
	}
	counts := map[rune]int{}
	quoted := false
	for _, r := range header {
		switch {
		case r == '"':
			quoted = !quoted
		case !quoted && (r == ',' || r == ';' || r == '\t' || r == '|'):
			counts[r]++
		}
	}
	best, n := ',', 0
	for _, r := range []rune{',', ';', '\t', '|'} {
		if counts[r] > n {
			best, n = r, counts[r]
		}
	}
	return best
}

// NormalizeDomain turns a website into its bare host: "https://www.Acme.com/x"
// is "acme.com".
func NormalizeDomain(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(u.Hostname(), "www.")
}

// LinkedInKey is the comparable form of a LinkedIn URL: host and path, no
// scheme, "www.", query or trailing slash, lower-cased.
func LinkedInKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	host := strings.TrimPrefix(u.Hostname(), "www.")
	if i := strings.Index(host, "linkedin.com"); i > 0 {
		host = host[i:] // de.linkedin.com is linkedin.com
	}
	return host + strings.TrimRight(u.EscapedPath(), "/")
}

// legalSuffixes are dropped when comparing company names.
var legalSuffixes = map[string]bool{
	"inc": true, "incorporated": true, "llc": true, "ltd": true, "limited": true, "gmbh": true, "ag": true,
	"sa": true, "sas": true, "srl": true, "spa": true, "sro": true, "plc": true, "corp": true, "corporation": true,
	"co": true, "bv": true, "nv": true, "ab": true, "as": true, "oy": true, "kk": true, "pjsc": true, "llp": true,
}

// NameKey is the comparable form of a company name: lower-cased words
// without punctuation or a trailing legal form.
func NameKey(s string) string {
	var words []string
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			words = append(words, b.String())
			b.Reset()
		}
	}
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		case r == '.':
			// "s.r.o." is one word
		default:
			flush()
		}
	}
	flush()
	for len(words) > 1 && legalSuffixes[words[len(words)-1]] {
		words = words[:len(words)-1]
	}
	return strings.Join(words, " ")
}

// importIndex finds records on file by every key an import matches on.
type importIndex struct {
	companyByApollo, companyByDomain, companyByLinkedIn, companyByName map[string]int
	personByApollo, personByLinkedIn, personByEmail, personByName      map[string]int
}

func (ix *importIndex) addCompany(c Company, i int) {
	put := func(m map[string]int, k string) {
		if k != "" {
			if _, ok := m[k]; !ok {
				m[k] = i
			}
		}
	}
	put(ix.companyByApollo, c.ApolloID)
	put(ix.companyByDomain, NormalizeDomain(c.Domain))
	put(ix.companyByLinkedIn, LinkedInKey(c.LinkedIn))
	put(ix.companyByName, NameKey(c.Name))
}

func (ix *importIndex) addPerson(p Person, i int) {
	put := func(m map[string]int, k string) {
		if k != "" {
			if _, ok := m[k]; !ok {
				m[k] = i
			}
		}
	}
	put(ix.personByApollo, p.ApolloID)
	put(ix.personByLinkedIn, LinkedInKey(p.LinkedIn))
	put(ix.personByEmail, strings.ToLower(strings.TrimSpace(p.Email)))
	put(ix.personByName, strings.ToLower(strings.TrimSpace(p.Name))+"|"+p.CompanyID)
}

func lookup(m map[string]int, k string) (int, bool) {
	if k == "" {
		return 0, false
	}
	i, ok := m[k]
	return i, ok
}

// ImportOptions are the import's settings.
type ImportOptions struct {
	Segment Segment
	Tier    int
	By      string
	Now     string // RFC 3339, stamped on created records
	NewID   func() string
}

// planner carries one import: the records as they will stand, the indexes
// that match against them, and what has been touched.
type planner struct {
	o       ImportOptions
	plan    ImportPlan
	all     []Company
	persons []Person
	ix      *importIndex
	// Which records the import changed or created, and which companies
	// already have their row.
	touchedCompany, createdCompany, reported map[int]bool
	touchedPerson, createdPerson             map[int]bool
}

// PlanImport matches the records against the dataset and plans the writes.
func PlanImport(d Dataset, format string, companies []CompanyRecord, people []PersonRecord, o ImportOptions) ImportPlan {
	pl := &planner{
		o:       o,
		plan:    ImportPlan{Format: format, Rows: []ImportRow{}},
		all:     append([]Company(nil), d.Companies...),
		persons: append([]Person(nil), d.People...),
		ix: &importIndex{
			companyByApollo: map[string]int{}, companyByDomain: map[string]int{}, companyByLinkedIn: map[string]int{}, companyByName: map[string]int{},
			personByApollo: map[string]int{}, personByLinkedIn: map[string]int{}, personByEmail: map[string]int{}, personByName: map[string]int{},
		},
		touchedCompany: map[int]bool{}, createdCompany: map[int]bool{}, reported: map[int]bool{},
		touchedPerson: map[int]bool{}, createdPerson: map[int]bool{},
	}
	for i, c := range pl.all {
		pl.ix.addCompany(c, i)
	}
	for i, p := range pl.persons {
		pl.ix.addPerson(p, i)
	}
	for _, r := range companies {
		pl.company(r, true)
	}
	for _, r := range people {
		pl.person(r)
	}
	for i := range pl.all {
		if pl.touchedCompany[i] {
			pl.plan.Companies = append(pl.plan.Companies, pl.all[i])
		}
	}
	for i := range pl.persons {
		if pl.touchedPerson[i] {
			pl.plan.People = append(pl.plan.People, pl.persons[i])
		}
	}
	return pl.plan
}

// fillBlank sets an empty field from the import and notes the change.
func fillBlank(changes *[]string, field string, dst *string, v string) {
	if *dst == "" && v != "" {
		*dst = v
		*changes = append(*changes, field)
	}
}

// company finds or creates the company of a record; -1 when the record
// names none. row says the record is a company row of its own (a person's
// company gets a row only when it is created or changed).
func (pl *planner) company(r CompanyRecord, row bool) int {
	name := strings.TrimSpace(r.Name)
	if name == "" && r.Domain == "" {
		if row {
			pl.plan.Rows = append(pl.plan.Rows, ImportRow{Action: "skip", Kind: "company", Reason: "no name"})
			pl.plan.Skipped++
		}
		return -1
	}
	ix := pl.ix
	i, ok := lookup(ix.companyByApollo, r.ApolloID)
	if !ok {
		i, ok = lookup(ix.companyByDomain, NormalizeDomain(r.Domain))
	}
	if !ok {
		i, ok = lookup(ix.companyByLinkedIn, LinkedInKey(r.LinkedIn))
	}
	if !ok {
		i, ok = lookup(ix.companyByName, NameKey(name))
	}
	if !ok {
		return pl.createCompany(r, name)
	}
	c := &pl.all[i]
	var changes []string
	fillBlank(&changes, "domain", &c.Domain, NormalizeDomain(r.Domain))
	fillBlank(&changes, "linkedin", &c.LinkedIn, strings.TrimSpace(r.LinkedIn))
	fillBlank(&changes, "apollo_id", &c.ApolloID, r.ApolloID)
	if len(changes) > 0 {
		pl.touchedCompany[i] = true
		if !pl.createdCompany[i] && !pl.reported[i] {
			pl.plan.Updated.Companies++
		}
	}
	if pl.reported[i] {
		return i
	}
	pl.reported[i] = true
	switch {
	case len(changes) > 0:
		pl.plan.Rows = append(pl.plan.Rows, ImportRow{Action: "update", Kind: "company", Name: c.Name, Changes: changes})
	case row:
		pl.plan.Rows = append(pl.plan.Rows, ImportRow{Action: "skip", Kind: "company", Name: c.Name, Reason: "already on record"})
		pl.plan.Skipped++
	}
	return i
}

func (pl *planner) createCompany(r CompanyRecord, name string) int {
	if name == "" {
		name = NormalizeDomain(r.Domain)
	}
	c := Company{ID: pl.o.NewID(), Name: name, Domain: NormalizeDomain(r.Domain), LinkedIn: strings.TrimSpace(r.LinkedIn),
		ApolloID: r.ApolloID, Segment: pl.o.Segment, Tier: pl.o.Tier, CreatedAt: pl.o.Now, CreatedBy: pl.o.By}
	pl.all = append(pl.all, c)
	i := len(pl.all) - 1
	pl.ix.addCompany(c, i)
	pl.createdCompany[i], pl.touchedCompany[i], pl.reported[i] = true, true, true
	pl.plan.Created.Companies++
	pl.plan.Rows = append(pl.plan.Rows, ImportRow{Action: "create", Kind: "company", Name: c.Name})
	return i
}

// person matches or creates one person record.
func (pl *planner) person(r PersonRecord) {
	name := strings.TrimSpace(r.Name)
	if name == "" {
		pl.plan.Rows = append(pl.plan.Rows, ImportRow{Action: "skip", Kind: "person", Company: r.Company.Name, Reason: "no name"})
		pl.plan.Skipped++
		return
	}
	ci := pl.company(r.Company, false)
	companyID, companyName := "", r.Company.Name
	if ci >= 0 {
		companyID, companyName = pl.all[ci].ID, pl.all[ci].Name
	}
	ix := pl.ix
	pi, ok := lookup(ix.personByApollo, r.ApolloID)
	if !ok {
		pi, ok = lookup(ix.personByLinkedIn, LinkedInKey(r.LinkedIn))
	}
	if !ok {
		pi, ok = lookup(ix.personByEmail, strings.ToLower(strings.TrimSpace(r.Email)))
	}
	if !ok {
		pi, ok = lookup(ix.personByName, strings.ToLower(name)+"|"+companyID)
	}
	if !ok {
		p := Person{ID: pl.o.NewID(), Name: name, Title: r.Title, CompanyID: companyID, Email: strings.TrimSpace(r.Email),
			LinkedIn: strings.TrimSpace(r.LinkedIn), Location: r.Location, ApolloID: r.ApolloID, CreatedAt: pl.o.Now, CreatedBy: pl.o.By}
		if companyID == "" {
			p.Employer = r.Company.Name
		}
		pl.persons = append(pl.persons, p)
		n := len(pl.persons) - 1
		ix.addPerson(p, n)
		pl.createdPerson[n], pl.touchedPerson[n] = true, true
		pl.plan.Created.People++
		pl.plan.Rows = append(pl.plan.Rows, ImportRow{Action: "create", Kind: "person", Name: name, Company: companyName})
		return
	}
	p := &pl.persons[pi]
	var changes []string
	fillBlank(&changes, "title", &p.Title, r.Title)
	fillBlank(&changes, "email", &p.Email, strings.TrimSpace(r.Email))
	fillBlank(&changes, "linkedin", &p.LinkedIn, strings.TrimSpace(r.LinkedIn))
	fillBlank(&changes, "location", &p.Location, r.Location)
	fillBlank(&changes, "apollo_id", &p.ApolloID, r.ApolloID)
	row := ImportRow{Action: "skip", Kind: "person", Name: p.Name, Company: companyName}
	var warnings []string
	if companyID != "" && p.CompanyID != companyID {
		warnings = append(warnings, "Apollo places them at "+companyName+" now — record the move by hand")
	}
	if r.Title != "" && p.Title != "" && !strings.EqualFold(r.Title, p.Title) && !contains(changes, "title") {
		warnings = append(warnings, "title in Apollo: "+r.Title)
	}
	if len(changes) > 0 {
		pl.touchedPerson[pi] = true
		if !pl.createdPerson[pi] {
			pl.plan.Updated.People++
		}
		row.Action, row.Changes = "update", changes
	} else {
		pl.plan.Skipped++
		warnings = append([]string{"already on record"}, warnings...)
	}
	row.Reason = strings.Join(warnings, "; ")
	pl.plan.Rows = append(pl.plan.Rows, row)
}

func contains(xs []string, x string) bool {
	for _, s := range xs {
		if s == x {
			return true
		}
	}
	return false
}
