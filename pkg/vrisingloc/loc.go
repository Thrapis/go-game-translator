package vrisingloc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/Thrapis/go-game-translator/internal/xliff"
)

type table struct {
	Codes json.RawMessage
	Nodes []node
}

type node struct {
	Guid string
	Text string
}

var (
	guidPattern    = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	controlPattern = regexp.MustCompile(`<[/#a-zA-Z][^<>\r\n]*>|\{[^{}\r\n]+\}|\[:[A-Za-z]+\]`)
	colorOpen      = regexp.MustCompile(`^<(?:teal[1-4]|red[1-3]|white|yellow[12]|green1|gray1|statscolor|skillcolor|blood|unholy|illusion|frost|chaos|storm|epic|rare|legendary|teamcolor0[1-4])>$`)
	genderPattern  = regexp.MustCompile(`\[[mfn]\]`)
	variantBreak   = regexp.MustCompile(`\\r\\n|\\n|\r?\n`)
)

func parseTable(raw []byte) (table, error) {
	var data table
	err := json.Unmarshal(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}), &data)
	if err != nil {
		return table{}, err
	}
	if len(data.Nodes) == 0 || !bytes.HasPrefix(bytes.TrimSpace(data.Codes), []byte("[")) {
		return table{}, fmt.Errorf("expected a localization table with Codes and Nodes")
	}
	seen := make(map[string]bool, len(data.Nodes))
	for _, row := range data.Nodes {
		if !guidPattern.MatchString(row.Guid) || seen[row.Guid] {
			return table{}, fmt.Errorf("invalid or duplicate GUID %q", row.Guid)
		}
		seen[row.Guid] = true
	}
	return data, nil
}

func pieces(text string) []xliff.Piece {
	var out []xliff.Piece
	end := 0
	for _, m := range controlPattern.FindAllStringIndex(text, -1) {
		if end < m[0] {
			out = append(out, xliff.Piece{Text: text[end:m[0]]})
		}
		out = append(out, xliff.Piece{Text: text[m[0]:m[1]], Code: true})
		end = m[1]
	}
	if end < len(text) || len(out) == 0 {
		out = append(out, xliff.Piece{Text: text[end:]})
	}
	return out
}

func exportDocument(en table, lang string, reference map[string]string, old map[string]xliff.Unit) xliff.File {
	doc := xliff.File{
		Original: "V Rising/English.json", SourceLang: "en", TargetLang: lang,
		LooseTargetCodes: lang != "be",
	}
	for _, row := range en.Nodes {
		if strings.TrimSpace(row.Text) == "" {
			continue
		}
		unit := xliff.Unit{ID: row.Guid, Source: pieces(row.Text)}
		if lang == "be" {
			if strings.HasPrefix(row.Text, "[n]") || strings.HasPrefix(row.Text, "[f]") || strings.HasPrefix(row.Text, "[m]") {
				unit.Note = "Keep gender selectors at the start of their variants. A single noun selector can change to match the Belarusian noun."
			}
			if prior, ok := old[row.Guid]; ok && xliff.Plain(prior.Source) == row.Text && prior.Target != nil {
				target := xliff.Plain(prior.Target)
				if strings.TrimSpace(target) != "" && sameControls(row.Text, target) {
					unit.Target, unit.State = pieces(target), prior.State
				}
			}
		} else if target := reference[row.Guid]; strings.TrimSpace(target) != "" {
			unit.Target, unit.State = pieces(target), "final"
		}
		doc.Units = append(doc.Units, unit)
	}
	return doc
}

func readBelarusian(r io.Reader) (map[string]xliff.Unit, error) {
	doc, problems, err := xliff.Read(r)
	if err != nil {
		return nil, err
	}
	if doc.SourceLang != "en" || doc.TargetLang != "be" || len(doc.Units) == 0 {
		return nil, fmt.Errorf("expected a nonempty en–be XLIFF")
	}
	if len(problems) != 0 {
		return nil, fmt.Errorf("%d unit(s) with invalid placeholders; first: %s: %s",
			len(problems), problems[0].ID, problems[0].Reason)
	}
	units := make(map[string]xliff.Unit, len(doc.Units))
	for _, unit := range doc.Units {
		if _, duplicate := units[unit.ID]; duplicate || !guidPattern.MatchString(unit.ID) {
			return nil, fmt.Errorf("invalid or duplicate GUID %q", unit.ID)
		}
		units[unit.ID] = unit
	}
	return units, nil
}

func compileTable(en table, units map[string]xliff.Unit) (table, int, error) {
	return compileTableWithProgress(en, units, func() {})
}

func compileTableWithProgress(en table, units map[string]xliff.Unit, advance func()) (table, int, error) {
	out := table{Codes: en.Codes, Nodes: slices.Clone(en.Nodes)}
	found, translated := 0, 0
	for i, row := range en.Nodes {
		unit, ok := units[row.Guid]
		if !ok {
			advance()
			continue
		}
		found++
		target := xliff.Plain(unit.Target)
		if strings.TrimSpace(target) == "" {
			advance()
			continue
		}
		if xliff.Plain(unit.Source) != row.Text {
			return table{}, 0, fmt.Errorf("%s: English source changed; refresh the XLIFF", row.Guid)
		}
		if !sameControls(row.Text, target) {
			return table{}, 0, fmt.Errorf("%s: target changes game controls or gender variant structure", row.Guid)
		}
		out.Nodes[i].Text = target
		translated++
		advance()
	}
	if found != len(units) {
		return table{}, 0, fmt.Errorf("XLIFF contains %d GUID(s) absent from current English; refresh the XLIFF", len(units)-found)
	}
	return out, translated, nil
}

func sameControls(source, target string) bool {
	srcGender := genderPattern.FindAllString(source, -1)
	tgtGender := genderPattern.FindAllString(target, -1)
	if len(srcGender) != len(tgtGender) {
		return false
	}
	if len(srcGender) == 0 {
		return sameTokens(source, target)
	}
	if len(srcGender) == 1 {
		return strings.HasPrefix(source, srcGender[0]) == strings.HasPrefix(target, tgtGender[0]) && sameTokens(source, target)
	}
	srcLines := variantBreak.Split(source, -1)
	tgtLines := variantBreak.Split(target, -1)
	if !slices.Equal(srcGender, tgtGender) || len(srcLines) != len(tgtLines) ||
		!slices.Equal(variantBreak.FindAllString(source, -1), variantBreak.FindAllString(target, -1)) {
		return false
	}
	for i, line := range srcLines {
		marker := genderPattern.FindString(line)
		if marker != "" && !strings.HasPrefix(tgtLines[i], marker) || !sameTokens(line, tgtLines[i]) {
			return false
		}
	}
	return true
}

func sameTokens(source, target string) bool {
	src, _, srcBalanced := colorStructure(controlPattern.FindAllString(source, -1), false)
	tgt, _, tgtBalanced := colorStructure(controlPattern.FindAllString(target, -1), false)
	if srcBalanced {
		return tgtBalanced && src == tgt
	}
	// Some stock strings have unbalanced colors. Preserve their original
	// control order rather than treating those colors as movable spans.
	srcTags, srcArgs := tokens(source)
	tgtTags, tgtArgs := tokens(target)
	return slices.Equal(srcTags, tgtTags) && slices.Equal(srcArgs, tgtArgs)
}

// colorStructure sorts sibling color spans and arguments within each scope.
// Other controls stay in order and act as boundaries between sortable runs.
func colorStructure(controls []string, inColor bool) (string, []string, bool) {
	var structure strings.Builder
	var movable []string
	flush := func() {
		slices.Sort(movable)
		for _, token := range movable {
			fmt.Fprintf(&structure, "%d:%s", len(token), token)
		}
		movable = movable[:0]
	}
	for len(controls) > 0 {
		token := controls[0]
		controls = controls[1:]
		switch {
		case token == "</c>":
			flush()
			return structure.String(), controls, inColor
		case colorOpen.MatchString(token):
			contents, rest, balanced := colorStructure(controls, true)
			if !balanced {
				return "", nil, false
			}
			movable = append(movable, token+contents+"</c>")
			controls = rest
		case token[0] == '{':
			movable = append(movable, token)
		default:
			flush()
			fmt.Fprintf(&structure, "|%d:%s", len(token), token)
		}
	}
	flush()
	return structure.String(), nil, !inColor
}

func tokens(text string) (tags, args []string) {
	for _, token := range controlPattern.FindAllString(text, -1) {
		if token[0] == '{' {
			args = append(args, token)
		} else {
			tags = append(tags, token)
		}
	}
	slices.Sort(args)
	return tags, args
}
