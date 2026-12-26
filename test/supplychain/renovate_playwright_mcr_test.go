package supplychain

// Playwright image via MCR catalog (#360, part 2). Spec items covered:
//   1 TestRenovateMcrCustomDatasource: custom datasource "mcr" reads the catalog tags API.
//   2 TestRenovateMcrRegexManager: regex manager matches the real pins in both files.
//   3 TestRenovateMcrDockerDisabledOnly: docker datasource disabled for the image, custom.mcr not.
//   4 TestRenovateMcrPlaywrightGroup: group keeps both packages, covers custom.regex; age stays 3 days.

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

type mcrDatasource struct {
	URL        string   `json:"defaultRegistryUrlTemplate"`
	Format     string   `json:"format"`
	Transforms []string `json:"transformTemplates"`
}

type mcrManager struct {
	CustomType    string   `json:"customType"`
	FilePatterns  []string `json:"managerFilePatterns"`
	MatchStrings  []string `json:"matchStrings"`
	DatasourceTpl string   `json:"datasourceTemplate"`
	VersioningTpl string   `json:"versioningTemplate"`
}

type mcrRule struct {
	Names       []string `json:"matchPackageNames"`
	Datasources []string `json:"matchDatasources"`
	UpdateTypes []string `json:"matchUpdateTypes"`
	Managers    []string `json:"matchManagers"`
	Enabled     *bool    `json:"enabled"`
	GroupName   string   `json:"groupName"`
}

type mcrConfig struct {
	MinimumReleaseAge string                   `json:"minimumReleaseAge"`
	CustomDatasources map[string]mcrDatasource `json:"customDatasources"`
	CustomManagers    []mcrManager             `json:"customManagers"`
	PackageRules      []mcrRule                `json:"packageRules"`
}

const mcrImage = "mcr.microsoft.com/playwright"

func loadMcrConfig(t *testing.T) mcrConfig {
	t.Helper()
	var c mcrConfig
	if err := json.Unmarshal([]byte(readRepoFile(t, "renovate.json")), &c); err != nil {
		t.Fatalf("renovate.json: %v", err)
	}
	return c
}

func mcrHas(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func TestRenovateMcrCustomDatasource(t *testing.T) {
	ds, ok := loadMcrConfig(t).CustomDatasources["mcr"]
	if !ok {
		t.Fatalf("customDatasources has no \"mcr\"")
	}
	if !strings.HasPrefix(ds.URL, "https://mcr.microsoft.com/api/v1/catalog/") || !strings.Contains(ds.URL, "/tags?reg=mar") {
		t.Errorf("defaultRegistryUrlTemplate %q must be https://mcr.microsoft.com/api/v1/catalog/.../tags?reg=mar", ds.URL)
	}
	if ds.Format != "json" {
		t.Errorf("format = %q, want json", ds.Format)
	}
	tr := strings.Join(ds.Transforms, "\n")
	for _, want := range []string{`$contains(name, "-noble")`, `"version": name`, `"releaseTimestamp": createdDate`, `"digest": digest`} {
		if !strings.Contains(tr, want) {
			t.Errorf("transformTemplates %q lack %q", ds.Transforms, want)
		}
	}
}

func TestRenovateMcrRegexManager(t *testing.T) {
	files := []string{".gitlab-ci.yml", ".github/workflows/visual-regression.yml"}
	var m *mcrManager
	for _, cm := range loadMcrConfig(t).CustomManagers {
		if cm.DatasourceTpl == "custom.mcr" {
			cm := cm
			m = &cm
			break
		}
	}
	if m == nil {
		t.Fatalf("no customManagers entry with datasourceTemplate custom.mcr")
	}
	if m.CustomType != "regex" {
		t.Errorf("customType = %q, want regex", m.CustomType)
	}
	if m.VersioningTpl != "docker" {
		t.Errorf("versioningTemplate = %q, want docker", m.VersioningTpl)
	}
	for _, f := range files {
		covered := false
		for _, fp := range m.FilePatterns {
			// Renovate writes a regex pattern as /.../.
			if re, err := regexp.Compile(strings.TrimSuffix(strings.TrimPrefix(fp, "/"), "/")); err == nil && re.MatchString(f) {
				covered = true
			}
		}
		if !covered {
			t.Errorf("managerFilePatterns %v do not cover %s", m.FilePatterns, f)
		}
	}
	if len(m.MatchStrings) == 0 {
		t.Fatalf("no matchStrings")
	}
	named := regexp.MustCompile(`\(\?<([A-Za-z_]\w*)>`)
	for _, f := range files {
		body := readRepoFile(t, f)
		found := false
		for _, ms := range m.MatchStrings {
			re, err := regexp.Compile(named.ReplaceAllString(ms, `(?P<$1>`))
			if err != nil {
				t.Errorf("matchString %q does not compile: %v", ms, err)
				continue
			}
			for _, sm := range re.FindAllStringSubmatch(body, -1) {
				g := map[string]string{}
				for i, n := range re.SubexpNames() {
					if n != "" {
						g[n] = sm[i]
					}
				}
				if g["depName"] != mcrImage {
					continue
				}
				found = true
				if !regexp.MustCompile(`^v\d+\.\d+\.\d+-noble$`).MatchString(g["currentValue"]) {
					t.Errorf("%s: currentValue %q is not like v1.2.3-noble", f, g["currentValue"])
				}
				if !regexp.MustCompile(`^sha256:[0-9a-f]{64}$`).MatchString(g["currentDigest"]) {
					t.Errorf("%s: currentDigest %q is not sha256:<64 hex>", f, g["currentDigest"])
				}
			}
		}
		if !found {
			t.Errorf("%s: no match with depName %s", f, mcrImage)
		}
	}
}

func TestRenovateMcrDockerDisabledOnly(t *testing.T) {
	rules := loadMcrConfig(t).PackageRules
	idx := -1
	for i, r := range rules {
		// A rule limited to some update types (#347's digest rule) does not
		// turn the package off, so it is not the rule this checks.
		if mcrHas(r.Names, mcrImage) && r.Enabled != nil && !*r.Enabled && len(r.UpdateTypes) == 0 {
			if len(r.Datasources) == 1 && r.Datasources[0] == "docker" {
				idx = i
			} else {
				t.Errorf("rule %d disables %s with matchDatasources %v, want exactly [docker]", i, mcrImage, r.Datasources)
			}
		}
	}
	if idx < 0 {
		t.Fatalf("no packageRule disables %s for matchDatasources [docker]", mcrImage)
	}
	for i := idx + 1; i < len(rules); i++ {
		r := rules[i]
		if mcrHas(r.Names, mcrImage) && r.Enabled != nil && *r.Enabled &&
			(len(r.Datasources) == 0 || mcrHas(r.Datasources, "docker")) {
			t.Errorf("rule %d, after the disabling rule, re-enables %s for docker", i, mcrImage)
		}
	}
}

func TestRenovateMcrPlaywrightGroup(t *testing.T) {
	c := loadMcrConfig(t)
	if c.MinimumReleaseAge != "3 days" {
		t.Errorf("minimumReleaseAge = %q, want \"3 days\"", c.MinimumReleaseAge)
	}
	for _, r := range c.PackageRules {
		if r.GroupName != "playwright" {
			continue
		}
		if !mcrHas(r.Names, mcrImage) || !mcrHas(r.Names, "@playwright/test") {
			t.Errorf("playwright group must list %s and @playwright/test, has %v", mcrImage, r.Names)
		}
		if !mcrHas(r.Managers, "custom.regex") {
			t.Errorf("playwright group matchManagers %v must include custom.regex", r.Managers)
		}
		return
	}
	t.Fatalf("no packageRule with groupName \"playwright\"")
}
