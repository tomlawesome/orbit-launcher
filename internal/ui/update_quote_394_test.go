package ui

// #394: the recovery command's words and the installer's message tail, as
// the stopped screen shows and copies them.

import (
	"reflect"
	"testing"
)

// The command is split at the spaces the shell would split it at: a
// double-quoted folder name is one word, and a quote that never closes
// runs to the end.
func TestQuote394_ShellWordsKeepQuotedPartsWhole(t *testing.T) {
	for _, c := range []struct {
		name, command string
		want          []string
	}{
		{"double quotes", `cd "my folder" && ls`, []string{"cd", `"my folder"`, "&&", "ls"}},
		{"escaped quote inside double quotes", `echo "a \" b" c`, []string{"echo", `"a \" b"`, "c"}},
		{"single quotes", `cd 'my folder' ls`, []string{"cd", `'my folder'`, "ls"}},
		{"unclosed single quote", `echo 'abc def`, []string{"echo", `'abc def`}},
		{"unclosed double quote", `echo "abc def`, []string{"echo", `"abc def`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := shellWords(c.command); !reflect.DeepEqual(got, c.want) {
				t.Errorf("shellWords(%q) = %q, want %q", c.command, got, c.want)
			}
		})
	}
}

// A character the terminal would have to escape becomes bash's $'\xHH'
// form wherever it stands, closing and reopening the quote it is in, so
// the word still reads as one; printable text and the command's own
// backslashes stay as written.
func TestQuote394_VisibleCommandEscapesHiddenCharactersInsideEveryKindOfQuote(t *testing.T) {
	for _, c := range []struct {
		name, command, want string
	}{
		{"bare", "a\x01b", `a$'\x01'b`},
		{"single quoted", "'a\x01b'", `'a'$'\x01''b'`},
		{"double quoted", "\"a\x01b\"", `"a"$'\x01'"b"`},
		{"dollar quoted", "$'a\x01b'", `$'a\x01b'`},
		{"bidi override, as its bytes", "a\u202eb", `a$'\xe2\x80\xae'b`},
		{"after a closed quote", "'x'\x01", `'x'$'\x01'`},
		{"backslash then hidden, bare", "a\\\x01b", `a$'\x01'b`},
		{"backslash then hidden, double quoted", "\"a\\\x01b\"", `"a\\"$'\x01'"b"`},
		{"backslash then hidden, dollar quoted", "$'a\\\x01b'", `$'a\\\x01b'`},
		{"printable backslash stays", `a\ b`, `a\ b`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := visibleCommand(c.command); got != c.want {
				t.Errorf("visibleCommand(%q) = %q, want %q", c.command, got, c.want)
			}
		})
	}
}

// A blank line in the installer's message stays a blank row in the tail.
func TestQuote394_FitTailKeepsABlankLineAsABlankRow(t *testing.T) {
	got := fitTail([]string{"first", "", "last"}, 40, 4, 10)
	want := []string{"first", "", "last"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("fitTail = %q, want %q", got, want)
	}
}
