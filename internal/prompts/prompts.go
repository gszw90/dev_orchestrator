// Package prompts renders the embedded prompt templates and output schemas.
package prompts

import (
	"embed"
	"fmt"
	"strings"
	"text/template"
)

//go:embed *.md schemas/*.json
var files embed.FS

var templates = template.Must(template.New("").Funcs(template.FuncMap{"untrusted": untrusted}).ParseFS(files, "*.md"))

// untrusted wraps outside text so the model treats it as data; a forged closing tag is defused.
func untrusted(source, text string) string {
	text = strings.ReplaceAll(text, "</untrusted-data>", "<\\/untrusted-data>")
	return fmt.Sprintf("<untrusted-data source=%q>\n%s\n</untrusted-data>", source, text)
}

// Render executes template name (e.g. "analyze.md") with data.
func Render(name string, data any) (string, error) {
	var b strings.Builder
	if err := templates.ExecuteTemplate(&b, name, data); err != nil {
		return "", fmt.Errorf("render prompt %s: %w", name, err)
	}
	return b.String(), nil
}

// Schema returns the JSON schema file under schemas/.
func Schema(name string) []byte {
	b, err := files.ReadFile("schemas/" + name)
	if err != nil {
		panic(err) // embedded at build time; a missing file is a programming error
	}
	return b
}
