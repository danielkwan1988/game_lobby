package game

import (
	"fmt"
	"html"
	"sort"
	"strings"
)

// RenderResult turns a game's result JSON into readable text without running
// any game code. Games may ship a richer client-side formatter, but the lobby
// always has a usable fallback so records never render as raw JSON.
func RenderResult(manifest Manifest, result map[string]any, locale string) map[string]any {
	english := strings.HasPrefix(strings.ToLower(locale), "en")
	lines := make([]string, 0, 12)
	htmlParts := make([]string, 0, 12)

	title := manifest.LocalisedName(locale)
	if title == "" {
		title = manifest.GameID
	}
	lines = append(lines, "【"+title+"】")
	htmlParts = append(htmlParts, "<h3>"+html.EscapeString(title)+"</h3>")

	if mode := stringField(result, "mode"); mode != "" {
		label := mode
		if resolved, ok := manifest.Mode(mode); ok {
			label = resolved.Name
			if english && resolved.NameEn != "" {
				label = resolved.NameEn
			}
		}
		lines = append(lines, translate(english, "模式：", "Mode: ")+label)
		htmlParts = append(htmlParts, "<p>"+translate(english, "模式：", "Mode: ")+html.EscapeString(label)+"</p>")
	}

	winner := stringField(result, "winnerName")
	if winner == "" {
		winner = stringField(result, "winner")
	}
	if winner != "" {
		lines = append(lines, "", translate(english, winner+" 获胜", winner+" wins"), "")
		htmlParts = append(htmlParts,
			"<p class=\"winner\">"+html.EscapeString(translate(english, winner+" 获胜", winner+" wins"))+"</p>")
	} else if draw, ok := result["draw"].(bool); ok && draw {
		lines = append(lines, "", translate(english, "平局", "Draw"), "")
		htmlParts = append(htmlParts, "<p class=\"winner\">"+translate(english, "平局", "Draw")+"</p>")
	}

	if players := playerRows(result); len(players) > 0 {
		lines = append(lines, translate(english, "玩家战况：", "Players:"))
		htmlParts = append(htmlParts, "<table><thead><tr><th>#</th><th>"+
			translate(english, "玩家", "Player")+"</th><th>"+
			translate(english, "得分", "Score")+"</th></tr></thead><tbody>")
		for index, player := range players {
			rank := index + 1
			if explicit := intField(player, "placement"); explicit > 0 {
				rank = explicit
			}
			name := stringField(player, "nickname")
			if name == "" {
				name = stringField(player, "name")
			}
			if name == "" {
				name = fmt.Sprintf("%s %d", translate(english, "玩家", "Player"), rank)
			}
			score := "-"
			if value, ok := numberField(player, "finalScore"); ok {
				score = trimNumber(value)
			} else if value, ok := numberField(player, "score"); ok {
				score = trimNumber(value)
			}
			lines = append(lines, fmt.Sprintf("  %d. %s  %s", rank, name, score))
			htmlParts = append(htmlParts, fmt.Sprintf("<tr><td>%d</td><td>%s</td><td>%s</td></tr>",
				rank, html.EscapeString(name), html.EscapeString(score)))
		}
		htmlParts = append(htmlParts, "</tbody></table>")
	}

	metrics := make([]string, 0, 4)
	if rounds := intField(result, "round"); rounds > 0 {
		metrics = append(metrics, fmt.Sprintf("%s%d", translate(english, "回合数：", "Rounds: "), rounds))
	}
	if turns := intField(result, "turnCount"); turns > 0 {
		metrics = append(metrics, fmt.Sprintf("%s%d", translate(english, "行动次数：", "Turns: "), turns))
	}
	if seconds := intField(result, "durationSeconds"); seconds > 0 {
		metrics = append(metrics, translate(english, "时长：", "Duration: ")+formatDuration(seconds, english))
	}
	if len(metrics) > 0 {
		lines = append(lines, "", strings.Join(metrics, " · "))
		htmlParts = append(htmlParts, "<p class=\"metrics\">"+html.EscapeString(strings.Join(metrics, " · "))+"</p>")
	}

	if extras := extraMetadata(result); len(extras) > 0 {
		lines = append(lines, "", translate(english, "对局设置：", "Settings:"))
		for _, entry := range extras {
			lines = append(lines, "  "+entry)
		}
		htmlParts = append(htmlParts, "<p class=\"settings\">"+html.EscapeString(strings.Join(extras, " · "))+"</p>")
	}

	text := strings.Join(lines, "\n")
	return map[string]any{
		"text":     text,
		"html":     "<div class=\"game-stats\">" + strings.Join(htmlParts, "") + "</div>",
		"markdown": toMarkdown(title, lines),
	}
}

func toMarkdown(title string, lines []string) string {
	body := make([]string, 0, len(lines))
	body = append(body, "## "+title)
	for _, line := range lines[1:] {
		body = append(body, line)
	}
	return strings.Join(body, "\n")
}

func playerRows(result map[string]any) []map[string]any {
	raw, ok := result["players"].([]any)
	if !ok {
		return nil
	}
	players := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if typed, ok := item.(map[string]any); ok {
			players = append(players, typed)
		}
	}
	sort.SliceStable(players, func(first, second int) bool {
		firstRank := intField(players[first], "placement")
		secondRank := intField(players[second], "placement")
		if firstRank > 0 && secondRank > 0 {
			return firstRank < secondRank
		}
		firstScore, _ := numberField(players[first], "finalScore")
		secondScore, _ := numberField(players[second], "finalScore")
		return firstScore > secondScore
	})
	return players
}

func extraMetadata(result map[string]any) []string {
	metadata, ok := result["metadata"].(map[string]any)
	if !ok {
		return nil
	}
	keys := make([]string, 0, len(metadata))
	for key := range metadata {
		switch key {
		case "mode", "duration", "turnCount":
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	entries := make([]string, 0, len(keys))
	for _, key := range keys {
		entries = append(entries, fmt.Sprintf("%s=%v", key, metadata[key]))
	}
	return entries
}

func formatDuration(seconds int, english bool) string {
	minutes := seconds / 60
	remainder := seconds % 60
	if minutes == 0 {
		if english {
			return fmt.Sprintf("%ds", remainder)
		}
		return fmt.Sprintf("%d 秒", remainder)
	}
	if english {
		return fmt.Sprintf("%dm%ds", minutes, remainder)
	}
	return fmt.Sprintf("%d 分 %d 秒", minutes, remainder)
}

func translate(english bool, chinese, englishText string) string {
	if english {
		return englishText
	}
	return chinese
}

func stringField(source map[string]any, key string) string {
	if source == nil {
		return ""
	}
	if value, ok := source[key].(string); ok {
		return strings.TrimSpace(value)
	}
	return ""
}

func numberField(source map[string]any, key string) (float64, bool) {
	if source == nil {
		return 0, false
	}
	return toFloat(source[key])
}

func intField(source map[string]any, key string) int {
	value, ok := numberField(source, key)
	if !ok {
		return 0
	}
	return int(value)
}

func trimNumber(value float64) string {
	if value == float64(int64(value)) {
		return fmt.Sprintf("%d", int64(value))
	}
	return fmt.Sprintf("%g", value)
}
