package richview

// LinesBottom is where the nth line of what was last laid out ends, in
// pixels from the top, as -webkit-line-clamp counts them: 0 when there are
// fewer lines. Lines side by side (a list's marker and its text) are one.
func (v *View) LinesBottom(n int) int {
	bot := 0
	for i := range v.d.lines {
		ln := &v.d.lines[i]
		if ln.f1 <= ln.f0 || ln.top < bot {
			continue
		}
		bot = ln.bot
		if n--; n == 0 {
			return bot
		}
	}
	return 0
}
