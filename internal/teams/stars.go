package teams

import (
	"maps"
	"math"
	"strconv"
	"strings"
)

// Ratings in app cards: Rating shows one, Input.Rating asks for one.

// mostStars is Teams' own limit, and what is assumed without a max is 5.
const mostStars = 10

func number(o map[string]any, k string) (float64, bool) {
	v, err := strconv.ParseFloat(text(o, k), 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

func starsOf(o map[string]any) int {
	if n, ok := number(o, "max"); ok && n >= 1 {
		return int(min(n, mostStars))
	}
	return 5
}

// starLine is v out of most stars, the last one whole from its half on.
func starLine(v float64, most int) string {
	full := int(math.Floor(max(0, min(v, float64(most))) + 0.5))
	return strings.Repeat("★", full) + strings.Repeat("☆", most-full)
}

func starNumber(v float64) string {
	s := strconv.FormatFloat(v, 'f', -1, 64)
	return say(s, strings.Replace(s, ".", ",", 1))
}

// rating is a Rating as a line of text.
func rating(o map[string]any) string {
	v, ok := number(o, "value")
	if !ok {
		return ""
	}
	v = math.Round(v*10) / 10
	s := starLine(v, starsOf(o)) + " " + starNumber(v)
	if n, ok := number(o, "count"); ok && n > 0 {
		s += " (" + strconv.FormatFloat(n, 'f', 0, 64) + ")"
	}
	return s
}

// starChoices is an Input.Rating as a list to choose from, the most stars
// first.
func starChoices(o map[string]any) map[string]any {
	most, step := starsOf(o), 1.0
	if isTrue(o, "allowHalfSteps") {
		step = 0.5
	}
	var all []any
	for v := float64(most); v > 0; v -= step {
		all = append(all, map[string]any{"title": starLine(math.Floor(v), most) + " " + starNumber(v), "value": strconv.FormatFloat(v, 'f', -1, 64)})
	}
	in := maps.Clone(o)
	in["type"], in["choices"], in["isMultiSelect"] = "Input.ChoiceSet", all, false
	return in
}
