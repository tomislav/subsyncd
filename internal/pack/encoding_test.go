package pack

import (
	"fmt"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
)

var (
	serbianCyrillic = []string{
		"Где си био синоћ?",
		"Љубав је у ваздуху, Њего.",
		"Ћути и слушај, Ђорђе.",
		"Џеп му је пун, а Јована нема.",
	}
	russian = []string{
		"Поезд опять опоздал.",
		"Она открыла окно и выглянула.",
		"Нам надо поговорить о вчерашнем.",
		"Никто не ждал бурю так скоро.",
	}
	croatian = []string{
		"Čekaj, gdje je Đuro?",
		"Šuti i slušaj, molim te.",
		"Žao mi je, ćao.",
	}
	czech     = []string{"Příliš žluťoučký kůň úpěl ďábelské ódy.", "Už je pozdě, půjdeme domů."}
	polish    = []string{"Zażółć gęślą jaźń.", "Łódź jest daleko, ale pojedziemy."}
	hungarian = []string{"Árvíztűrő tükörfúrógép.", "Őszintén szólva, nem tudom."}
	romanian  = []string{"Ştiinţa şi învăţătura.", "Mâine plecăm la ţară."}
	slovenian = []string{"Čez cesto je šel počasi.", "Žal mi je, ampak ne grem."}
)

func timestamp(second int, separator string) string {
	return fmt.Sprintf("00:%02d:%02d%s000", second/60, second%60, separator)
}

// cycle returns count lines taken in turn from lines.
func cycle(lines []string, count int) []string {
	out := make([]string, count)
	for index := range out {
		out[index] = lines[index%len(lines)]
	}
	return out
}

func plainSRT(lines []string) string {
	var cues []string
	for index, line := range lines {
		cues = append(cues, timestamp(index*3+1, ",")+" --> "+timestamp(index*3+2, ","), line)
	}
	return srt(cues...)
}

func fontSRT(lines []string) string {
	tagged := make([]string, len(lines))
	for index, line := range lines {
		tagged[index] = `<font color="#ffff00">` + line + `</font>`
	}
	return plainSRT(tagged)
}

// dualSRT puts an English line under every subtitle line, as two-language
// learner subtitles do.
func dualSRT(lines []string) string {
	paired := make([]string, len(lines))
	for index, line := range lines {
		paired[index] = line + "\nThe train was late again, and nobody said a word about it."
	}
	return plainSRT(paired)
}

// fansubASS has a full Aegisub header, several styles and actor names, override
// tags and \N breaks, so ASCII letters outnumber the dialogue's letters.
func fansubASS(lines []string) string {
	var b strings.Builder
	b.WriteString("[Script Info]\nTitle: Episode 01\nScriptType: v4.00+\nWrapStyle: 0\nScaledBorderAndShadow: yes\nPlayResX: 1920\nPlayResY: 1080\nYCbCr Matrix: TV.709\n\n")
	b.WriteString("[V4+ Styles]\nFormat: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding\n")
	b.WriteString("Style: Default,Arial,72,&H00FFFFFF,&H000000FF,&H00000000,&H64000000,-1,0,0,0,100,100,0,0,1,3,1,2,60,60,50,204\n")
	b.WriteString("Style: Signs,Trebuchet MS,60,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,2,0,8,10,10,10,204\n\n")
	b.WriteString("[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n")
	for index, line := range lines {
		start := fmt.Sprintf("0:%02d:%02d.00", (index*3+1)/60, (index*3+1)%60)
		end := fmt.Sprintf("0:%02d:%02d.50", (index*3+2)/60, (index*3+2)%60)
		text := line
		if index%2 == 1 {
			text = `{\i1}` + strings.Replace(line, " ", `\N`, 1) + `{\i0}`
		}
		fmt.Fprintf(&b, "Dialogue: 0,%s,%s,Default,Narrator,0,0,0,,%s\n", start, end, text)
	}
	return b.String()
}

func styledVTT(lines []string) string {
	var b strings.Builder
	b.WriteString("WEBVTT\n\n")
	for index, line := range lines {
		fmt.Fprintf(&b, "%s --> %s line:85%% position:50%% align:center size:80%%\n<c.yellow>%s</c>\n\n", timestamp(index*3+1, "."), timestamp(index*3+2, "."), line)
	}
	return b.String()
}

// legacyLines reports the text that must survive decoding: each line, split
// at the first space where fansubASS inserts a \N break.
func legacyLines(lines []string) []string {
	var out []string
	for _, line := range lines {
		out = append(out, strings.SplitN(line, " ", 2)...)
	}
	return out
}

func TestLegacyCodepageIsDetectedFromTheText(t *testing.T) {
	formats := []struct {
		name      string
		extension string
		build     func([]string) string
	}{
		{"plain SRT", ".srt", plainSRT},
		{"SRT with a font tag on every cue", ".srt", fontSRT},
		{"two-language SRT", ".srt", dualSRT},
		{"fansub ASS", ".ass", fansubASS},
		{"styled WebVTT", ".vtt", styledVTT},
	}
	languages := []struct {
		name     string
		codepage *charmap.Charmap
		lines    []string
	}{
		{"Serbian Cyrillic", charmap.Windows1251, serbianCyrillic},
		{"Russian", charmap.Windows1251, russian},
		{"Croatian", charmap.Windows1250, croatian},
		{"Czech", charmap.Windows1250, czech},
		{"Polish", charmap.Windows1250, polish},
		{"Hungarian", charmap.Windows1250, hungarian},
		{"Romanian", charmap.Windows1250, romanian},
		{"Slovenian", charmap.Windows1250, slovenian},
	}
	for _, language := range languages {
		for _, format := range formats {
			for _, count := range []int{1, 5, 300} {
				t.Run(fmt.Sprintf("%s %s %d", language.name, format.name, count), func(t *testing.T) {
					lines := cycle(language.lines, count)
					encoded, err := language.codepage.NewEncoder().Bytes([]byte(format.build(lines)))
					if err != nil {
						t.Fatal(err)
					}
					text, _, err := normalizeSubtitle(encoded, format.extension)
					if err != nil {
						t.Fatalf("normalize: %v", err)
					}
					for _, want := range legacyLines(lines) {
						if !strings.Contains(string(text), want) {
							t.Fatalf("decoded text lacks %q:\n%.600s", want, text)
						}
					}
				})
			}
		}
	}
}

// A file whose only non-ASCII letters stand alone, with no word around them,
// gives no evidence of Cyrillic and stays Windows-1250.
func TestLegacyCodepageWithoutEvidenceIsWindows1250(t *testing.T) {
	encoded, err := charmap.Windows1250.NewEncoder().Bytes([]byte(plainSRT([]string{"Á...", "Ő? Ó!"})))
	if err != nil {
		t.Fatal(err)
	}
	if got := legacyCodepage(encoded); got != charmap.Windows1250 {
		t.Fatalf("codepage = %v, want Windows-1250", got)
	}
}
