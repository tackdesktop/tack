package report

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	routineRe = regexp.MustCompile(`^goroutine \d+ (?:gp=\S+ )?(?:m=\S+ )?(?:mp=\S+ )?\[([a-z A-Z]+)`)
	placeRe   = regexp.MustCompile(`^\t(.+):(\d+)(?: \+0x[0-9a-f]+)?`)
	signalRe  = regexp.MustCompile(`^\[signal (SIG[A-Z]+)`)
	// What the runtime itself says holds nothing of the person's but, at
	// times, numbers.
	runtimeSays = regexp.MustCompile(`^(?:panic: runtime error: |fatal error: )([a-zA-Z][a-zA-Z ,'/-]*)`)
)

// parseCrash reads the runtime's crash output: what kind it was and the
// functions of the goroutine that broke. ok is false when it holds none.
func parseCrash(s string) (map[string]any, bool) {
	kind, says := "", ""
	var frames []any
	in, fn := false, ""
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSuffix(l, "\r")
		if m := runtimeSays.FindStringSubmatch(l); m != nil && kind == "" {
			kind, says = "runtime error", strings.TrimSpace(m[1])
			if strings.HasPrefix(l, "fatal") {
				kind = "fatal error"
			}
			continue
		}
		if strings.HasPrefix(l, "panic: ") && kind == "" {
			kind, says = "panic", "(its message stays on the computer)"
			continue
		}
		if m := signalRe.FindStringSubmatch(l); m != nil {
			if kind == "" {
				kind = "signal"
			}
			says = strings.TrimSpace(says + " " + m[1])
			continue
		}
		if routineRe.MatchString(l) {
			if in || len(frames) > 0 {
				break // the first one is the one that broke
			}
			in = true
			continue
		}
		if !in {
			continue
		}
		if l == "" {
			break
		}
		if m := placeRe.FindStringSubmatch(l); m != nil && fn != "" {
			line, _ := strconv.Atoi(m[2])
			file := place(m[1])
			frames = append(frames, map[string]any{"function": fn, "filename": file, "lineno": line, "in_app": strings.Contains(file, "clack/")})
			fn = ""
			continue
		}
		fn = function(l)
	}
	if kind == "" || len(frames) == 0 {
		return nil, false
	}
	for i, j := 0, len(frames)-1; i < j; i, j = i+1, j-1 { // the oldest call first
		frames[i], frames[j] = frames[j], frames[i]
	}
	if len(frames) > 60 {
		frames = frames[len(frames)-60:]
	}
	return map[string]any{"level": "fatal", "exception": map[string]any{"values": []any{map[string]any{"type": kind, "value": says,
		"mechanism": map[string]any{"type": "crash", "handled": false}, "stacktrace": map[string]any{"frames": frames}}}}}, true
}

// function is a call's name without its arguments, which are addresses.
func function(l string) string {
	l = strings.TrimPrefix(l, "created by ")
	if i := strings.Index(l, " in goroutine "); i > 0 {
		l = l[:i]
	}
	if i := strings.LastIndex(l, "("); i > 0 && strings.HasSuffix(l, ")") {
		l = l[:i]
	}
	return l
}

// place is a source file as the module names it. A build that kept this
// computer's folders loses them: they name the person.
func place(s string) string {
	for _, mark := range []string{"/pkg/mod/", "/libexec/src/", "/go/src/"} {
		if i := strings.LastIndex(s, mark); i >= 0 {
			return s[i+len(mark):]
		}
	}
	if !strings.HasPrefix(s, "/") && !(len(s) > 1 && s[1] == ':') {
		return s
	}
	for _, mark := range []string{"/clack/", "/tack/"} {
		if i := strings.Index(s, mark); i >= 0 {
			return "clack/" + s[i+len(mark):]
		}
	}
	return s[strings.LastIndexAny(s, `/\`)+1:]
}
