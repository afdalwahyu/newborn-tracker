package store_test

import (
	"database/sql"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var urlPattern = regexp.MustCompile(`https?://[^\s;,()]+`)

var sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// normaliseURL lowercases scheme and host, drops any fragment and trims a
// trailing slash so mirrors/canonical spellings compare consistently.
func normaliseURL(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse URL %q: %v", raw, err)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Fragment = ""
	u.Path = strings.TrimSuffix(u.Path, "/")
	return u.String()
}

// TestReferenceRowsHaveProvenance pins the structured provenance contract: every
// milestone, checkup and guidance row carries non-empty source_ref prose and a
// non-empty source_locator pinpoint, and points at an existing ref_source row.
func TestReferenceRowsHaveProvenance(t *testing.T) {
	st := newStore(t)
	db := st.DB()

	for _, table := range []string{"ref_milestone", "ref_checkup", "ref_guidance"} {
		for _, tc := range []struct {
			name string
			q    string
		}{
			{"empty source_locator", `SELECT COUNT(*) FROM ` + table + ` WHERE TRIM(source_locator) = ''`},
			{"empty source_ref", `SELECT COUNT(*) FROM ` + table + ` WHERE TRIM(source_ref) = ''`},
			{"locator longer than source_ref", `SELECT COUNT(*) FROM ` + table + ` WHERE LENGTH(source_locator) > LENGTH(source_ref)`},
			{"missing ref_source", `SELECT COUNT(*) FROM ` + table + ` r LEFT JOIN ref_source s ON s.id = r.ref_source_id WHERE s.id IS NULL`},
		} {
			if got := countRows(t, db, tc.q); got != 0 {
				t.Errorf("%s: %s = %d, want 0", table, tc.name, got)
			}
		}
	}

	// Sampled backfill shapes: milestone locator drops the document prefix;
	// checkup/guidance locators are the research-report pointer.
	for _, tc := range []struct {
		table, key, want string
	}{
		{"ref_milestone", "cdc:02m:01", "2 bulan, Social/Emotional, butir 1 (hal. 1)"},
		{"ref_milestone", "kpsp:03m:01", "Lampiran KPSP, umur 3 bulan, butir 1 (hal. 172)"},
		{"ref_checkup", "bf_newborn", "research/us-cdc-aap.md §1"},
		{"ref_guidance", "2", "research/who-growth-and-feeding.md §5"},
	} {
		var locator string
		pk := "code"
		if tc.table == "ref_guidance" {
			pk = "id"
		}
		if err := db.QueryRow(`SELECT source_locator FROM `+tc.table+` WHERE `+pk+` = ?`, tc.key).Scan(&locator); err != nil {
			t.Fatalf("read locator %s/%s: %v", tc.table, tc.key, err)
		}
		if locator != tc.want {
			t.Errorf("%s %s source_locator = %q, want %q", tc.table, tc.key, locator, tc.want)
		}
	}
}

// TestReferenceSourceURLPolicy enforces one canonical URL per document and the
// prose/canonical consistency rule:
//
//  1. every ref_source url is a non-empty http(s) URL with a host, and after
//     normalisation (lowercase scheme+host, no fragment, no trailing slash) all
//     ref_source urls are unique;
//  2. for every milestone/checkup/guidance row whose source_ref embeds at least
//     one http(s) URL, either one embedded URL normalises to the row's own
//     ref_source.url, or every embedded URL is a secondary document URL listed
//     in secondaryDocumentURLs below.
//
// Rule 2 catches the pre-fix KPSP conflict: the 14 KPSP checkup rows cited the
// IPANI URL while S_KPSP.url was the platform.who.int mirror, so neither branch
// held (the row's own canonical URL was absent and ipani.org was not in the
// secondary-document list). KPSP's ipani URL is now canonical, so those rows
// satisfy the first branch.
func TestReferenceSourceURLPolicy(t *testing.T) {
	st := newStore(t)
	db := st.DB()

	rows, err := db.Query(`SELECT id, url, notes FROM ref_source ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	canonical := map[string]string{} // id -> normalised url
	rawByID := map[string]string{}   // id -> raw url
	seen := map[string]string{}      // normalised url -> id
	for rows.Next() {
		var id, rawURL string
		var notes sql.NullString
		if err := rows.Scan(&id, &rawURL, &notes); err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(rawURL) == "" {
			t.Errorf("ref_source %s url is empty", id)
			continue
		}
		u, err := url.Parse(rawURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			t.Errorf("ref_source %s url %q is not a valid http/https URL", id, rawURL)
			continue
		}
		norm := normaliseURL(t, rawURL)
		rawByID[id] = rawURL
		canonical[id] = norm
		if other, dup := seen[norm]; dup {
			t.Errorf("duplicate ref_source url after normalisation: %s (%s) and %s (%s)", id, rawURL, other, rawByID[other])
			continue
		}
		seen[norm] = id
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	// Canonical URL decisions: the copy read and hashed is the source url; the
	// WHO-platform copy of Permenkes 66/2014 is recorded as a mirror.
	const kpspCanonical = "https://www.ipani.org/wp-content/uploads/2018/02/PMK-No.-66-ttg-Pemantauan-Tumbuh-Kembang-Anak.pdf"
	if rawByID["S_KPSP"] != kpspCanonical {
		t.Errorf("S_KPSP url = %q, want canonical IPANI copy %q", rawByID["S_KPSP"], kpspCanonical)
	}
	var kpspNotes string
	if err := db.QueryRow(`SELECT COALESCE(notes,'') FROM ref_source WHERE id = 'S_KPSP'`).Scan(&kpspNotes); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(kpspNotes, "https://platform.who.int/") || !strings.Contains(strings.ToLower(kpspNotes), "mirror") {
		t.Errorf("S_KPSP notes do not record the platform.who.int mirror: %q", kpspNotes)
	}

	secondary := map[string]bool{}
	for _, raw := range []string{
		"https://ayosehat.kemkes.go.id/pemberian-vitamin-a-rutin-cegah-penyakit-jaga-kesehatan-anak",
		"https://jdih.kemkes.go.id/storage/documents/pdfs/2014permenkes078.pdf",
		"https://jdih.kemkes.go.id/storage/documents/pdfs/2017permenkes015.pdf",
		"https://www.who.int/publications/i/item/9789240081864",
	} {
		secondary[normaliseURL(t, raw)] = true
	}

	for _, table := range []string{"ref_milestone", "ref_checkup", "ref_guidance"} {
		pk := "code"
		if table == "ref_guidance" {
			pk = "id"
		}
		tr, err := db.Query(`SELECT ` + pk + `, ref_source_id, source_ref FROM ` + table + ` ORDER BY ` + pk)
		if err != nil {
			t.Fatal(err)
		}
		for tr.Next() {
			var key, sourceID, sourceRef string
			if err := tr.Scan(&key, &sourceID, &sourceRef); err != nil {
				tr.Close()
				t.Fatal(err)
			}
			found := urlPattern.FindAllString(sourceRef, -1)
			if len(found) == 0 {
				continue
			}
			own := canonical[sourceID]
			matchedOwn := false
			allSecondary := true
			for _, raw := range found {
				norm := normaliseURL(t, raw)
				if own != "" && norm == own {
					matchedOwn = true
				}
				if !secondary[norm] {
					allSecondary = false
				}
			}
			if !matchedOwn && !allSecondary {
				t.Errorf("%s %s (source %s): source_ref cites URL(s) %v but neither matches canonical url %q nor is a listed secondary document URL; source_ref=%q",
					table, key, sourceID, found, own, sourceRef)
			}
		}
		if err := tr.Err(); err != nil {
			tr.Close()
			t.Fatal(err)
		}
		tr.Close()
	}

	// The unique-URL check must consider every ref_source row.
	ids := make([]string, 0, len(rawByID))
	for id := range rawByID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if len(ids) != 18 {
		t.Errorf("ref_source rows with valid urls = %d, want 18", len(ids))
	}
}

// TestReferenceSourceSHA256Policy pins the sha256 rule: non-NULL hashes are
// 64 lowercase hex characters; NULL hashes carry an explicit reason clause in
// notes of the form "sha256 NULL — no fetched source file was hashed: ...".
func TestReferenceSourceSHA256Policy(t *testing.T) {
	st := newStore(t)
	db := st.DB()
	rows, err := db.Query(`SELECT id, sha256, notes FROM ref_source ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	hashed, null := 0, 0
	for rows.Next() {
		var id string
		var sha, notes sql.NullString
		if err := rows.Scan(&id, &sha, &notes); err != nil {
			t.Fatal(err)
		}
		if sha.Valid {
			hashed++
			if !sha256Pattern.MatchString(sha.String) {
				t.Errorf("ref_source %s sha256 = %q, want 64 lowercase hex characters", id, sha.String)
			}
			continue
		}
		null++
		if !notes.Valid || !strings.Contains(notes.String, "sha256 NULL — no fetched source file was hashed:") {
			t.Errorf("ref_source %s has NULL sha256 without the explicit reason clause: notes=%q", id, notes.String)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if hashed != 2 || null != 16 {
		t.Errorf("sha256 presence = %d hashed / %d NULL, want 2 / 16", hashed, null)
	}
}
