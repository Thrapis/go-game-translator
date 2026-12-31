package goddessvoice

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var speechWord = regexp.MustCompile(`[\p{L}\p{M}'’ʼ]+`)

// A plus follows the stressed vowel. Inflections are listed separately because
// the stressed syllable can change across a paradigm.
var stressPositions = func() map[string]int {
	forms := `
дэмані+ца дэмані+цы дэмані+цу дэмані+цай дэмані+цаю дэмані+ц дэмані+цам дэмані+цамі дэмані+цах
дэ+ман дэ+мана дэ+ману дэ+манам дэ+мане дэ+маны дэ+манаў дэ+манамі дэ+манах
бая+цца баю+ся баі+шся баі+цца баі+мся баіце+ся бая+ўся бая+лася бая+ліся бо+йся бо+йцеся баючы+ся
глядзе+ць гляджу+ глядзі+ш глядзі+ць глядзі+м гледзіце+ глядзя+ць глядзе+ў глядзе+ла глядзе+лі глядзі+ глядзі+це гле+дзячы
уцячы+ уцяку+ уцячэ+ш уцячэ+ уцячо+м уцечаце+ уцяку+ць уцё+к уцякла+ уцякло+ уцяклі+ уцячы+це уцё+кшы
ма+лага малы+ мало+га мало+му малы+м мало+е мала+я мало+й малу+ю мало+ю малы+я малы+х малы+мі
няма+ кры+ху круці+ чака+й чака+йце
табе+ памро+м памры+ павесялі+мся звалі+ць гары+ць цягну+цца праця+гнуць напаі+ до+бра
сма+ку весяло+сць рабі+ запі+ прыхава+ла
грашы+ць адамкну+ць замкну+ць загубі+ сні+ліся прымі+ ду+мка дарэ+мна ве+рнешся про+ста пітво+м вада+ унутры+ ўнутры+
пяке+льны пяке+льная пяке+льнае пяке+льныя пяке+льнага пяке+льнай пяке+льных пяке+льнаму пяке+льным пяке+льную пяке+льнаю пяке+льнымі
лю+бы лю+бая лю+быя лю+бай лю+бага лю+бых лю+баму лю+бым лю+бую лю+баю лю+бымі
нала+да нала+ды нала+дзе нала+ду нала+дай нала+даю нала+д нала+дам нала+дамі нала+дах
балбата+ць балбачу+ балбо+чаш балбо+ча балбо+чам балбо+чаце балбо+чуць балбата+ў балбата+ла балбата+лі балбачы+ балбачы+це балбо+чучы
прагна+ць праганю+ праго+ніш праго+ніць праго+нім праго+ніце праго+няць прагна+ў прагна+ла прагна+лі прагані+ прагані+це прагна+ўшы
`
	positions := make(map[string]int)
	for _, marked := range strings.Fields(forms) {
		before, after, _ := strings.Cut(marked, "+")
		positions[before+after] = utf8.RuneCountInString(before)
	}
	return positions
}()

func addBelarusianStress(input string) string {
	return speechWord.ReplaceAllStringFunc(input, func(word string) string {
		position := stressPositions[strings.ToLower(word)]
		if position == 0 {
			return word
		}
		letters := []rune(word)
		return string(letters[:position]) + "\u0301" + string(letters[position:])
	})
}

func addBelarusianPronunciation(input string) string {
	return speechWord.ReplaceAllStringFunc(input, func(word string) string {
		switch strings.ToLower(word) {
		case "ноч", "ключ":
			return "[pronounce with hard final ch] " + word
		case "пачнём":
			return "[pronounce ч hard before н] " + word
		case "пычынаем", "пачынаем":
			return "[pronounce ч hard] " + word
		case "напаі", "напаі\u0301":
			return "[stress the final syllable] " + word
		}
		return word
	})
}
