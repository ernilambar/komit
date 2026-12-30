package app

import (
	"reflect"
	"strings"
	"testing"
)

func TestCleanSubjects(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want []string
	}{
		{
			name: "strips think blocks",
			raw:  "<think lang=\"en\">line one\nline two</think lang=\"en\">\nAdd parser",
			want: []string{"Add parser"},
		},
		{
			name: "strips numbering and bullets",
			raw:  "1. Add parser\n2) Fix parser\n- Add tests\n* Fix tests",
			want: []string{"Add parser", "Fix parser", "Add tests", "Fix tests"},
		},
		{
			name: "strips quotes and backticks",
			raw:  "\"Add parser\"\n'Fix parser'\n`Add tests`",
			want: []string{"Add parser", "Fix parser", "Add tests"},
		},
		{
			name: "keeps marks that do not wrap the line",
			raw: "Rename `foo` to `bar`\n`komit status` shows count\nIgnore files in dist/*\n" +
				"`foo` calls `bar`\n**Parser** and **lexer** cleanup for **komit**\n'foo' replaces 'bar'",
			want: []string{
				"Rename `foo` to `bar`", "`komit status` shows count", "Ignore files in dist/*",
				"`foo` calls `bar`", "**Parser** and **lexer** cleanup for **komit**", "'foo' replaces 'bar'",
			},
		},
		{
			name: "strips a wrapper around inner marks",
			raw:  "`Rename `foo` to `bar``\n'Don't drop the user's name'\n**Ignore `dist`**",
			want: []string{"Rename `foo` to `bar`", "Don't drop the user's name", "Ignore `dist`"},
		},
		{
			name: "drops lines of only marks",
			raw:  "***\n\"\n``\nAdd parser",
			want: []string{"Add parser"},
		},
		{
			name: "drops code fences",
			raw:  "```text\nAdd parser\n```\n  ```\n```Fix parser```",
			want: []string{"Add parser", "Fix parser"},
		},
		{
			name: "strips conventional prefixes",
			raw:  "feat: Add parser\nfix(parser)!: Fix nil pointer\nchore!: Bump dependencies\ndocs(readme): Update usage",
			want: []string{"Add parser", "Fix nil pointer", "Bump dependencies", "Update usage"},
		},
		{
			name: "removes trailing period and capitalizes",
			raw:  "add parser.\nFIX PARSER.",
			want: []string{"Add parser", "FIX PARSER"},
		},
		{
			name: "drops empty long and duplicate lines",
			raw: "\n\n-\n*\n" + strings.Repeat("a", 73) +
				"\nAdd parser.\nadd parser",
			want: []string{"Add parser"},
		},
		{
			name: "keeps exactly 72 characters",
			raw:  strings.Repeat("a", 72),
			want: []string{"A" + strings.Repeat("a", 71)},
		},
		{
			name: "capitalizes non-ascii first rune",
			raw:  "éclair support",
			want: []string{"Éclair support"},
		},
		{
			name: "validates a single user-written line",
			raw:  "  1. `feat: add parser.`  ",
			want: []string{"Add parser"},
		},
		{
			name: "empty input yields nothing",
			raw:  "",
			want: nil,
		},
		{
			name: "combined messy output",
			raw: "<think lang=\"en\">\nI should suggest:\n</think lang=\"en\">\n" +
				"1. feat(parser): add validation.\n" +
				"2) - add error handling.\n" +
				"3. `fix: nil pointer in parser.`\n" +
				"4. add validation\n",
			want: []string{"Add validation", "Add error handling", "Nil pointer in parser"},
		},
		{
			name: "drops preamble ending in a colon",
			raw:  "Here are 2 commit subjects:\n\nAdd parser\nFix parser",
			want: []string{"Add parser", "Fix parser"},
		},
		{
			name: "strips markdown bold and headings",
			raw:  "**Add parser**\n# Fix tests\n## \n#123 stays",
			want: []string{"Add parser", "Fix tests", "#123 stays"},
		},
		{
			name: "drops reasoning after an unclosed think tag",
			raw:  "Add parser\n<think>\nI should add a parser",
			want: []string{"Add parser"},
		},
		{
			name: "drops control and format runes",
			raw:  "Add\u200B parser\rFix\x1b parser\tnow\u00AD\U000E0041\u2028tail",
			want: []string{"Add parser Fix parser now tail"},
		},
		{
			name: "drops a line of only unsafe runes",
			raw:  "\x1b\x00\u202E\nAdd parser",
			want: []string{"Add parser"},
		},
		{
			name: "trims joiners at the edges",
			raw:  "\u200d- Add parser.\u200d\n\u200c\u200d\nfeat: fix bug\u200c.",
			want: []string{"Add parser", "Fix bug"},
		},
		{
			name: "handles CRLF line endings",
			raw:  "Add parser\r\nFix bug\r\n",
			want: []string{"Add parser", "Fix bug"},
		},
		{
			name: "drops reasoning before a stray closing think tag",
			raw:  "I should add a parser\n</think>\nAdd parser",
			want: []string{"Add parser"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := cleanSubjects(tt.raw)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("cleanSubjects(%q) = %#v, want %#v", tt.raw, got, tt.want)
			}
		})
	}
}

func TestCleanInput(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{name: "keeps a plain subject", in: "add parser.", want: "Add parser"},
		{name: "keeps a trailing backtick", in: "Rename `foo` to `bar`", want: "Rename `foo` to `bar`"},
		{name: "rejects a conventional prefix", in: "Fix: crash on empty input", wantErr: true},
		{name: "rejects a scoped prefix", in: "feat(cli): add flag", wantErr: true},
		{name: "rejects a trailing colon", in: "Update docs:", wantErr: true},
		{name: "rejects an overlong subject", in: strings.Repeat("a", maxSubjectLen+1), wantErr: true},
		{name: "keeps a word that starts like a prefix", in: "Fixture cleanup", want: "Fixture cleanup"},
		{name: "rejects an embedded newline", in: "Add parser\nFix bug", wantErr: true},
		{name: "rejects an embedded tab", in: "Add\tparser", wantErr: true},
		{name: "rejects an ANSI escape", in: "Add \x1b[31mparser", wantErr: true},
		{name: "rejects a NUL byte", in: "Add\x00parser", wantErr: true},
		{name: "rejects a bidi override", in: "Add \u202Eparser", wantErr: true},
		{name: "rejects invalid UTF-8", in: "Add \xff parser", wantErr: true},
		{name: "rejects only-unsafe input", in: "\x1b\x00\u202E", wantErr: true},
		{name: "keeps a zero-width joiner emoji", in: "Add \U0001F468\u200D\U0001F469\u200D\U0001F467 support", want: "Add \U0001F468\u200D\U0001F469\u200D\U0001F467 support"},
		{name: "keeps a zero-width non-joiner", in: "Add \u200Cparser support", want: "Add \u200Cparser support"},
		{name: "rejects a joiner-only subject", in: "\u200d\u200c", wantErr: true},
		{name: "trims a trailing joiner", in: "Add parser\u200d", want: "Add parser"},
		{name: "trims a period hidden by a joiner", in: "Fix bug.\u200d", want: "Fix bug"},
		{name: "rejects a colon hidden by a joiner", in: "Update docs:\u200d", wantErr: true},
		{name: "rejects a prefix hidden by a joiner", in: "\u200dfeat: add parser", wantErr: true},
		{name: "rejects a line separator", in: "Add\u2028parser", wantErr: true},
		{name: "rejects a tag character", in: "Add\U000E0041 parser", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := cleanInput(tt.in)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Fatalf("cleanInput(%q) = %q, %v; want %q, error %v", tt.in, got, err, tt.want, tt.wantErr)
			}
		})
	}
}
