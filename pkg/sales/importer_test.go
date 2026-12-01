package sales

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func ids() func() string {
	n := 0
	return func() string { n++; return fmt.Sprintf("new%02d", n) }
}

const apolloPeople = "\ufeffFirst Name,Last Name,Title,Company,Email,Person Linkedin Url,Website,Company Linkedin Url,City,Country,Apollo Contact Id,Apollo Account Id\n" +
	"Anna,Berg,Head of Platform,Acme GmbH,anna@acme.com,https://www.linkedin.com/in/annaberg/,https://www.acme.com,https://linkedin.com/company/acme,Berlin,Germany,c1,a1\n" +
	"Bo,Chen,CTO,\"Beta, Inc.\",bo@beta.io,linkedin.com/in/bochen,beta.io,,,,c2,a2\n" +
	",,Nobody,Acme GmbH,,,,,,,,\n"

func TestParseCSVReadsApolloPeopleExport(t *testing.T) {
	format, companies, people, err := ParseCSV(apolloPeople)
	if err != nil || format != "people" || len(companies) != 0 || len(people) != 3 {
		t.Fatalf("format %q, %d companies, %d people, err %v", format, len(companies), len(people), err)
	}
	a := people[0]
	if a.Name != "Anna Berg" || a.Title != "Head of Platform" || a.Location != "Berlin, Germany" || a.ApolloID != "c1" ||
		a.Company.Name != "Acme GmbH" || a.Company.ApolloID != "a1" || a.Company.Domain != "https://www.acme.com" {
		t.Fatalf("first row = %+v", a)
	}
	if people[1].Company.Name != "Beta, Inc." {
		t.Fatalf("a quoted comma is part of the name: %q", people[1].Company.Name)
	}
}

func TestParseCSVReadsCompanyExportAndRefusesStrangers(t *testing.T) {
	format, companies, _, err := ParseCSV("Company,Website,# Employees,Apollo Account Id\nAcme,acme.com,40,a1\n")
	if err != nil || format != "companies" || len(companies) != 1 || companies[0].ApolloID != "a1" {
		t.Fatalf("format %q companies %+v err %v", format, companies, err)
	}
	if _, _, _, err := ParseCSV("foo,bar\n1,2\n"); !errors.Is(err, ErrUnknownCSV) {
		t.Fatalf("err = %v, want ErrUnknownCSV", err)
	}
}

func TestNormalizers(t *testing.T) {
	for in, want := range map[string]string{"https://www.Acme.com/about": "acme.com", "acme.com": "acme.com", "": "", "http://sub.acme.co.uk": "sub.acme.co.uk"} {
		if got := NormalizeDomain(in); got != want {
			t.Errorf("NormalizeDomain(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"https://www.linkedin.com/in/AnnaBerg/": "linkedin.com/in/annaberg",
		"linkedin.com/in/annaberg?trk=x":        "linkedin.com/in/annaberg",
		"https://de.linkedin.com/in/annaberg":   "linkedin.com/in/annaberg",
	} {
		if got := LinkedInKey(in); got != want {
			t.Errorf("LinkedInKey(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"Acme GmbH": "acme", "Beta, Inc.": "beta", "Gamma s.r.o.": "gamma", "AG": "ag", "Open Innovation AI": "open innovation ai"} {
		if got := NameKey(in); got != want {
			t.Errorf("NameKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPlanImportCreatesCompaniesAndPeopleOnce(t *testing.T) {
	format, cs, ps, _ := ParseCSV(apolloPeople)
	plan := PlanImport(Dataset{}, format, cs, ps, ImportOptions{Segment: SegmentIntegrator, Tier: 2, By: "tim", NewID: ids()})
	if plan.Created != (ImportCounts{Companies: 2, People: 2}) || plan.Skipped != 1 {
		t.Fatalf("created %+v skipped %d rows %+v", plan.Created, plan.Skipped, plan.Rows)
	}
	if len(plan.Companies) != 2 || plan.Companies[0].Segment != SegmentIntegrator || plan.Companies[0].Tier != 2 || plan.Companies[0].Domain != "acme.com" {
		t.Fatalf("companies %+v", plan.Companies)
	}
	if plan.People[0].CompanyID != plan.Companies[0].ID {
		t.Fatal("a person must point at the company created for them")
	}
}

func TestPlanImportMatchesWhatIsOnRecordAndOnlyFillsBlanks(t *testing.T) {
	d := Dataset{
		Companies: []Company{{ID: "acme", Name: "ACME", Domain: "acme.com", Segment: SegmentDream100, Notes: "hand notes"}},
		People: []Person{
			{ID: "anna", Name: "Anna Berg", CompanyID: "acme", Title: "Platform Lead", LinkedIn: "https://linkedin.com/in/annaberg"},
			{ID: "bo", Name: "Bo Chen", CompanyID: "acme", Email: "bo@beta.io"},
		},
	}
	format, cs, ps, _ := ParseCSV(apolloPeople)
	plan := PlanImport(d, format, cs, ps, ImportOptions{Segment: SegmentIntegrator, NewID: ids()})

	if plan.Created.People != 0 {
		t.Fatalf("both people are on record (LinkedIn, email): %+v", plan.Rows)
	}
	var anna, bo ImportRow
	for _, r := range plan.Rows {
		switch r.Name {
		case "Anna Berg":
			anna = r
		case "Bo Chen":
			bo = r
		}
	}
	if anna.Action != "update" || strings.Join(anna.Changes, ",") != "email,location,apollo_id" || !strings.Contains(anna.Reason, "title in Apollo: Head of Platform") {
		t.Fatalf("anna: %+v — the title is not overwritten, only reported", anna)
	}
	if !strings.Contains(bo.Reason, "Apollo places them at Beta, Inc. now") {
		t.Fatalf("bo moved companies in Apollo and must not be moved silently: %+v", bo)
	}
	for _, p := range plan.People {
		if p.ID == "bo" && p.CompanyID != "acme" {
			t.Fatal("bo was moved by an import")
		}
	}
	for _, c := range plan.Companies {
		if c.ID == "acme" && (c.Segment != SegmentDream100 || c.Notes != "hand notes" || c.ApolloID != "a1") {
			t.Fatalf("acme matched by domain keeps its segment and notes and gains the Apollo id: %+v", c)
		}
	}
}

func TestPlanImportTwiceIsANoOp(t *testing.T) {
	format, cs, ps, _ := ParseCSV(apolloPeople)
	first := PlanImport(Dataset{}, format, cs, ps, ImportOptions{Segment: SegmentDream100, NewID: ids()})
	again := PlanImport(Dataset{Companies: first.Companies, People: first.People}, format, cs, ps, ImportOptions{Segment: SegmentDream100, NewID: ids()})
	if again.Created != (ImportCounts{}) || again.Updated != (ImportCounts{}) || len(again.Companies) != 0 || len(again.People) != 0 {
		t.Fatalf("a repeated import changed things: %+v", again)
	}
}

func TestParseCSVSniffsTheDelimiter(t *testing.T) {
	for name, data := range map[string]string{
		"pipes":      "Company|Name|Title|LinkedInURL\nCore42|Ann Lee|CTO, Core42|https://linkedin.com/in/ann\n",
		"semicolons": "Company;Name;Title;LinkedInURL\nCore42;Ann Lee;CTO, Core42;https://linkedin.com/in/ann\n",
		"tabs":       "Company\tName\tTitle\tLinkedInURL\nCore42\tAnn Lee\tCTO, Core42\thttps://linkedin.com/in/ann\n",
	} {
		t.Run(name, func(t *testing.T) {
			format, _, people, err := ParseCSV(data)
			if err != nil || format != "people" || len(people) != 1 {
				t.Fatalf("format %q people %d err %v", format, len(people), err)
			}
			p := people[0]
			if p.Name != "Ann Lee" || p.Title != "CTO, Core42" || p.Company.Name != "Core42" || p.LinkedIn != "https://linkedin.com/in/ann" {
				t.Fatalf("a comma inside a field of another delimiter stays text: %+v", p)
			}
		})
	}
}
