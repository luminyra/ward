package rpc

import (
	"io/fs"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// declarations finds, in ward's source, the errors and rules that clients
// see: their reason, their English message when it is one literal, and what
// follows it.
var declarations = regexp.MustCompile(
	`(ErrorDomain\.Error\(trans\.\w+,|veto\.(?:NewRule|NewRuleParams|Fail|FailParams)\()\s*"([A-Z0-9_]+)",\s*("(?:[^"\\]|\\.)*")\s*([,)+])`)

// Every error and rule that the source declares has a message in every
// language, and the English one says what the source says.
func TestTranslations(t *testing.T) {
	messages, err := Translations()
	if err != nil {
		t.Fatal(err)
	}
	if err := messages.Check(); err != nil {
		t.Error(err)
	}
	// The domain and application layers, the mail adapter and the ports;
	// internal/ward's rules check the configuration, which only its reader sees.
	source := os.DirFS("../..")
	keys := map[string]map[string]any{}
	english := messages.For("en")
	err = fs.WalkDir(source, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") ||
			strings.HasPrefix(path, "ward/") {
			return err
		}
		content, err := fs.ReadFile(source, path)
		if err != nil {
			return err
		}
		for _, found := range declarations.FindAllStringSubmatch(string(content), -1) {
			key, params := "veto/"+found[2], map[string]any{}
			if strings.HasPrefix(found[1], "ErrorDomain") {
				key = string(ErrorDomain) + "/" + found[2]
			}
			switch found[2] {
			case "UNKNOWN_PLACEHOLDER":
				params["placeholders"] = ""
			case "NO_INVITATION_KEY":
				params["app"] = ""
			}
			keys[key] = params
			declared, err := strconv.Unquote(found[3])
			if err != nil {
				return err
			}
			// Braces are doubled in a message file.
			if got, _ := english.Lookup(key, nil); found[4] != "+" && got != declared {
				t.Errorf("%s: en is %q, but %s declares %q", key, got, path, declared)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) < 30 {
		t.Fatalf("found only %v", slices.Sorted(maps.Keys(keys)))
	}
	if err := messages.Require(keys); err != nil {
		t.Error(err)
	}
}

func TestLanguage(t *testing.T) {
	messages, err := Translations()
	if err != nil {
		t.Fatal(err)
	}
	for header, want := range map[string]string{"": "en", "zh-CN,zh;q=0.9": "zh-CN", "zh-TW": "en", "fr": "en"} {
		if got := messages.For(header).Language(); got != want {
			t.Errorf("%q: got %s, want %s", header, got, want)
		}
	}
}
