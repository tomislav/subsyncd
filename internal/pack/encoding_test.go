package pack

import (
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
)

// legacySRT encodes an SRT whose cues hold lines in a Windows codepage.
func legacySRT(t *testing.T, codepage *charmap.Charmap, lines ...string) []byte {
	t.Helper()
	var cues []string
	for index, line := range lines {
		cues = append(cues, "00:00:"+twoDigits(index*3+1)+",000 --> 00:00:"+twoDigits(index*3+2)+",500", line)
	}
	encoded, err := codepage.NewEncoder().Bytes([]byte(srt(cues...)))
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

func twoDigits(value int) string {
	return string([]byte{byte('0' + value/10), byte('0' + value%10)})
}

func TestWindows1251CyrillicSubtitleDecodesAsCyrillic(t *testing.T) {
	// Serbian Cyrillic, including Ђ, Љ, Њ, Ћ, Џ and Ј, which Windows-1251
	// places below 0xC0.
	lines := []string{
		"<i>Где си био синоћ?</i>",
		"Љубав је у ваздуху, Њего.",
		"Ћути и слушај, Ђорђе.",
		"Џеп му је пун, а Јована нема.",
	}
	text, extension, err := normalizeSubtitle(legacySRT(t, charmap.Windows1251, lines...), ".srt")
	if err != nil || extension != ".srt" {
		t.Fatalf("normalize = %q, %v", extension, err)
	}
	for _, line := range lines {
		if !strings.Contains(string(text), line) {
			t.Fatalf("decoded text lacks %q:\n%s", line, text)
		}
	}
}

func TestWindows1250CroatianSubtitleStillDecodesAsLatin(t *testing.T) {
	lines := []string{
		"Čekaj, gdje je Đuro?",
		"Šuti i slušaj, molim te.",
		"Žao mi je, ćao.",
	}
	text, _, err := normalizeSubtitle(legacySRT(t, charmap.Windows1250, lines...), ".srt")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range lines {
		if !strings.Contains(string(text), line) {
			t.Fatalf("decoded text lacks %q:\n%s", line, text)
		}
	}
}

// A legacy file in a Latin language that happens to use many accented letters
// is still decoded as Windows-1250.
func TestWindows1250AccentHeavyTextIsNotMistakenForCyrillic(t *testing.T) {
	line := "Příliš žluťoučký kůň úpěl ďábelské ódy."
	text, _, err := normalizeSubtitle(legacySRT(t, charmap.Windows1250, line), ".srt")
	if err != nil || !strings.Contains(string(text), line) {
		t.Fatalf("decoded = %q, %v", text, err)
	}
}
