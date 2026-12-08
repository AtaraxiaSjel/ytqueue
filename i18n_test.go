package i18n_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

const (
	webRoot       = "web/static"
	extensionRoot = "extension"
)

type surface struct {
	name     string
	root     string
	catalogs map[string]map[string]string
}

// loadSurface reads the ru/en catalogs for one surface. A missing or
// malformed catalog fails the test with the file path.
func loadSurface(t *testing.T, name, root string) surface {
	t.Helper()

	catalogs := make(map[string]map[string]string, 2)
	for _, lang := range []string{"ru", "en"} {
		catalogs[lang] = loadCatalog(t, filepath.Join(root, "locales", lang+".js"), lang)
	}
	return surface{name: name, root: root, catalogs: catalogs}
}

func loadCatalog(t *testing.T, path, lang string) map[string]string {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	text := strings.TrimSpace(string(data))
	prefix := "I18N." + lang + " = "
	if !strings.HasPrefix(text, prefix) || !strings.HasSuffix(text, ";") {
		t.Fatalf("%s: expected a single %q assignment ending in ';'", path, prefix+"{...}")
	}

	body := strings.TrimSuffix(strings.TrimPrefix(text, prefix), ";")
	var catalog map[string]string
	if err := json.Unmarshal([]byte(body), &catalog); err != nil {
		t.Fatalf("%s: parse catalog body: %v", path, err)
	}
	if len(catalog) == 0 {
		t.Fatalf("%s: catalog is empty", path)
	}
	return catalog
}

func surfaces(t *testing.T) []surface {
	t.Helper()
	return []surface{
		loadSurface(t, "web", webRoot),
		loadSurface(t, "extension", extensionRoot),
	}
}

func missingKeys(have, want map[string]string) []string {
	var missing []string
	for key := range want {
		if _, ok := have[key]; !ok {
			missing = append(missing, key)
		}
	}
	sort.Strings(missing)
	return missing
}

func TestCatalogParity(t *testing.T) {
	for _, s := range surfaces(t) {
		if missing := missingKeys(s.catalogs["ru"], s.catalogs["en"]); len(missing) > 0 {
			t.Errorf("%s: keys missing from en catalog: %v", s.name, missing)
		}
		if missing := missingKeys(s.catalogs["en"], s.catalogs["ru"]); len(missing) > 0 {
			t.Errorf("%s: keys missing from ru catalog: %v", s.name, missing)
		}
	}
}

func TestSharedKeysMatch(t *testing.T) {
	web := loadSurface(t, "web", webRoot)
	extension := loadSurface(t, "extension", extensionRoot)

	shared := 0
	for _, lang := range []string{"ru", "en"} {
		for key, webValue := range web.catalogs[lang] {
			extensionValue, ok := extension.catalogs[lang][key]
			if !ok {
				continue
			}
			shared++
			if extensionValue != webValue {
				t.Errorf(
					"%s key %q differs: web=%q extension=%q",
					lang, key, webValue, extensionValue,
				)
			}
		}
	}
	t.Logf("compared %d shared key/language pairs", shared)
}

// namespaceLiteral catches keys passed to t() directly and keys carried
// through constants or helper arguments, so a constant cannot hide a missing
// catalog entry from the check.
var namespaceLiteral = regexp.MustCompile(
	`"(?:app|queue|item|settings|notify|err)\.[a-z0-9_]+(?:\.[a-z0-9_]+)*"`,
)

var dataI18nAttribute = regexp.MustCompile(`data-i18n(?:-[a-z-]+)?="([^"]+)"`)

func TestReferencedKeysExist(t *testing.T) {
	for _, s := range surfaces(t) {
		for _, path := range sourceFiles(t, s) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}

			text := string(data)
			references := make(map[string]struct{})
			for _, match := range namespaceLiteral.FindAllString(text, -1) {
				references[strings.Trim(match, `"`)] = struct{}{}
			}
			for _, match := range dataI18nAttribute.FindAllStringSubmatch(text, -1) {
				references[match[1]] = struct{}{}
			}

			for key := range references {
				for _, lang := range []string{"ru", "en"} {
					if _, ok := s.catalogs[lang][key]; !ok {
						t.Errorf(
							"%s: %s references key %q missing from the %s catalog",
							s.name, path, key, lang,
						)
					}
				}
			}
		}
	}
}

func sourceFiles(t *testing.T, s surface) []string {
	t.Helper()

	var files []string
	for _, pattern := range []string{"*.js", "*.html"} {
		matches, err := filepath.Glob(filepath.Join(s.root, pattern))
		if err != nil {
			t.Fatalf("%s: glob %s: %v", s.name, pattern, err)
		}
		files = append(files, matches...)
	}
	sort.Strings(files)
	if len(files) == 0 {
		t.Fatalf("%s: no source files under %s", s.name, s.root)
	}
	return files
}
