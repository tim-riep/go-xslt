package xsd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A schemaRule is one rule of XML Schema in one case. The schema document has
// the XML Schema namespace as its default, the target namespace "t" (prefix t)
// and the prefix u for "u".
type schemaRule struct {
	name string
	ver  int
	body string
	// want is what the schema is: "" for a correct one, "!" for one with an
	// error, or the constraint the error is to name (its beginning).
	want string
	// docs are instances: "+" (valid), "-" (invalid) or "-code " and the
	// element, whose t:, xs: and xsi: prefixes the runner binds.
	docs []string
}

// ruleHead begins a schema document with the target namespace ns.
func ruleHead(ns, attrs string) string {
	h := `<schema xmlns="http://www.w3.org/2001/XMLSchema" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:t="t" xmlns:u="u" xmlns:vc="http://www.w3.org/2007/XMLSchema-versioning" `
	if ns != "" {
		h += `targetNamespace="` + ns + `" `
	}
	return h + attrs + `>`
}

// ruleSchema makes a schema document of a body, which may begin with
// attributes of the schema element in brackets: "[blockDefault='#all']<…".
func ruleSchema(ns, body string) string {
	attrs := ""
	if strings.HasPrefix(body, "[") {
		attrs, body, _ = strings.Cut(body[1:], "]")
	}
	return ruleHead(ns, attrs) + body + `</schema>`
}

func ruleInstance(doc string) string {
	i := strings.IndexAny(doc[1:], " />") + 1
	return doc[:i] + ` xmlns:t="t" xmlns:u="u" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"` + doc[i:]
}

func runSchemaRules(t *testing.T, cases []schemaRule) {
	t.Helper()
	for _, tc := range cases {
		runSchemaRule(t, tc, ruleSchema("t", tc.body), "")
	}
}

func runSchemaRule(t *testing.T, tc schemaRule, schema, dir string) {
	t.Helper()
	for _, v := range versionsOf(tc.ver) {
		t.Run(tc.name+"/"+v.String(), func(t *testing.T) {
			s, err := Compile([]string{schema}, dir, v)
			switch {
			case errors.Is(err, ErrUnsupported):
				t.Fatal("no verdict on the schema")
			case (err == nil) != (tc.want == ""):
				t.Fatalf("want error %q, got %v", tc.want, err)
			case err != nil:
				if tc.want != "!" && !strings.HasPrefix(errCode(err), tc.want) {
					t.Errorf("want error %q, got %v (%s)", tc.want, err, errCode(err))
				}
				return
			}
			for _, d := range tc.docs {
				say, doc, _ := strings.Cut(d, "<")
				res, err := s.Validate(ruleInstance("<" + doc))
				if res == nil {
					t.Errorf("%s: no verdict: %v", d, err)
				} else if res.Valid != (say == "+") {
					t.Errorf("%s: valid=%v %v", d, res.Valid, err)
				} else if code := strings.TrimSpace(strings.TrimPrefix(say, "-")); !res.Valid && code != "" {
					if got := res.Errors[0].Code; !strings.HasPrefix(got, code) {
						t.Errorf("%s: error %s (%s)", d, got, res.Errors[0].Message)
					}
				}
			}
		})
	}
}

// ruleFiles writes the documents of a schema into a directory of its own: the
// names and the bodies in turns, "@" before a name for a document without a
// target namespace, "ns:" for one with another than t, "=" for a text as it is.
// It returns the text of the first one.
func ruleFiles(t *testing.T, files []string) (dir, main string) {
	t.Helper()
	dir = t.TempDir()
	for i := 0; i < len(files); i += 2 {
		name, ns, text := files[i], "t", ""
		if rest, ok := strings.CutPrefix(name, "="); ok {
			name, text = rest, files[i+1]
		} else {
			if rest, ok := strings.CutPrefix(name, "@"); ok {
				name, ns = rest, ""
			} else if n, rest, ok := strings.Cut(name, ":"); ok {
				name, ns = rest, n
			}
			text = ruleSchema(ns, files[i+1])
		}
		if i == 0 {
			main = text
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir, main
}
