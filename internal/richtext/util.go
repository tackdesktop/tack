package richtext

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/slack"
)

// SafeURL returns u (trimmed) if its scheme is safe to open, else "".
// Allowed: http, https, mailto, tel, sms, ftp, slack, and relative paths.
func SafeURL(u string) string {
	t := strings.TrimSpace(u)
	if t == "" {
		return ""
	}
	i := strings.IndexByte(t, ':')
	if i < 0 {
		if strings.HasPrefix(t, "/") || strings.HasPrefix(t, "#") {
			return t
		}
		return ""
	}
	switch strings.ToLower(t[:i]) {
	case "http", "https", "mailto", "tel", "slack", "ftp", "sms":
		return t
	}
	return ""
}

// SafeImage returns u if it is an absolute http(s) URL, else "".
func SafeImage(u string) string {
	t := strings.TrimSpace(u)
	l := strings.ToLower(t)
	if strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://") {
		return t
	}
	return ""
}

// NeedsProxy reports whether u is an authenticated Slack file URL that must
// be fetched with the session cookie (core.Fetch), e.g. files.slack.com.
func NeedsProxy(u string) bool {
	p, err := url.Parse(u)
	if err != nil || p.Host == "" {
		return false
	}
	h := strings.ToLower(p.Hostname())
	if h == "files.slack.com" || (strings.HasPrefix(h, "files") && strings.HasSuffix(h, ".slack.com")) {
		return true
	}
	return strings.HasSuffix(h, ".slack.com") && (strings.HasPrefix(p.Path, "/files-pri/") || strings.HasPrefix(p.Path, "/files-tmb/") || strings.HasPrefix(p.Path, "/files/"))
}

// image builds an *Image for a safe http(s) URL, or nil.
func image(u, alt string, w, h int) *Image {
	s := SafeImage(u)
	if s == "" {
		return nil
	}
	return &Image{URL: s, Alt: alt, W: w, H: h, Proxy: NeedsProxy(s)}
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// FormatDate renders Slack's date tokens ({date_num}, {date_slash},
// {date_long}, {date_long_full}, {date_long_pretty}, {date}, {date_pretty},
// {date_short}, {date_short_pretty}, {day_divider_pretty}, {time},
// {time_secs}, {ago}) in t's location, relative to now for the pretty and
// {ago} forms. Unknown tokens are left as is.
func FormatDate(t time.Time, format string) string {
	return formatDate(t, format, Now().In(t.Location()))
}

// Now is the clock that days are told by (tests set it).
var Now = time.Now

// Shown is the span's text as of now: a date's "Tomorrow" is "Today" a day later, and
// its time goes by the clock that is preferred now.
func (s *Span) Shown() string {
	if s.Kind == Date && s.Form != "" {
		if sec, err := strconv.ParseInt(s.ID, 10, 64); err == nil {
			return FormatDate(time.Unix(sec, 0), s.Form)
		}
	}
	return s.Text
}

// Time24 reports the "Show times with 24-hour clock" preference, which
// {time} and {time_secs} go by (uipref sets it).
var Time24 = func() bool { return false }

// localDate is the date token tok of Slack's formatDate in a language other
// than English. start: the token opens the text, and a relative day is
// capitalized.
func localDate(loc, tok string, t, now time.Time, start bool) (string, bool) {
	far := t.Sub(now) <= -262080*time.Minute || t.Sub(now) >= 262080*time.Minute
	date := func(o i18n.CalendarOpts) string { return i18n.CalendarDate(loc, t, o) }
	switch tok {
	case "date_slash":
		return i18n.FormatDayjs(loc, t, "L"), true
	case "date_long":
		return i18n.LongDate(loc, t, now), true
	case "date_long_full":
		return i18n.Weekday(loc, t, false) + ", " + date(i18n.CalendarOpts{}), true
	case "date_long_pretty":
		return i18n.LongDatePretty(loc, t, now, !start), true
	case "date", "date_pretty":
		if r := i18n.RelativeDay(loc, t, now, !start); r != "" && tok == "date_pretty" {
			return r, true
		}
		return date(i18n.CalendarOpts{ExcludeYear: !far}), true
	case "date_short":
		return date(i18n.CalendarOpts{ShortenMonth: true, ShortenDay: true}), true
	case "date_short_pretty":
		return i18n.ShortDatePretty(loc, t, now, !start), true
	case "day_divider_pretty":
		return i18n.DayDivider(loc, t, now, !start), true
	case "time", "time_secs":
		return i18n.Time(loc, t, Time24(), tok == "time_secs"), true
	case "ago":
		return i18n.TimeAgo(loc, t, now, false, false), true
	}
	return "", false
}

func formatDate(t time.Time, f string, now time.Time) string {
	if !strings.Contains(f, "{") {
		return f
	}
	o := t.Format("January ") + ordinal(t.Day())
	// excludeYearHelper: {date}, {date_long} and their pretty forms leave
	// the year out for a date within 182 days of now (262,080 minutes
	// either way)
	year := t.Format(", 2006")
	if d := t.Sub(now); d > -262080*time.Minute && d < 262080*time.Minute {
		year = ""
	}
	long := t.Format("Monday, ") + o + year
	date := o + year
	short := t.Format("Jan 2, 2006")
	rel := relativeDay(t, now)
	var b strings.Builder
	for i := 0; i < len(f); {
		if f[i] != '{' {
			b.WriteByte(f[i])
			i++
			continue
		}
		j := strings.IndexByte(f[i:], '}')
		if j < 0 {
			b.WriteString(f[i:])
			break
		}
		tok := f[i+1 : i+j]
		start := i == 0
		i += j + 1
		if loc := i18n.Locale(); loc != i18n.EnUS {
			if s, ok := localDate(loc, tok, t, now, start); ok {
				b.WriteString(s)
				continue
			}
		}
		pretty := func(fallback string) string {
			if rel == "" {
				return fallback
			}
			if start {
				return strings.ToUpper(rel[:1]) + rel[1:]
			}
			return rel
		}
		switch tok {
		case "date_num":
			b.WriteString(t.Format("2006-01-02"))
		case "date_slash":
			b.WriteString(t.Format("01/02/2006"))
		case "date_long":
			b.WriteString(long)
		case "date_long_full":
			b.WriteString(t.Format("Monday, January 2, 2006"))
		case "date_long_pretty":
			b.WriteString(pretty(long))
		case "date":
			b.WriteString(date)
		case "date_pretty":
			b.WriteString(pretty(date))
		case "date_short":
			b.WriteString(short)
		case "date_short_pretty":
			b.WriteString(pretty(short))
		case "day_divider_pretty":
			if rel != "" {
				b.WriteString(strings.ToUpper(rel[:1]) + rel[1:])
			} else if t.Year() == now.Year() {
				b.WriteString(t.Format("Monday, ") + o)
			} else {
				b.WriteString(long)
			}
		case "time":
			b.WriteString(t.Format(clock("3:04 PM", "15:04")))
		case "time_secs":
			b.WriteString(t.Format(clock("3:04:05 PM", "15:04:05")))
		case "ago":
			b.WriteString(ago(t, now))
		default:
			b.WriteString("{" + tok + "}")
		}
	}
	return b.String()
}

func clock(h12, h24 string) string {
	if Time24() {
		return h24
	}
	return h12
}

// relativeDay returns "today", "yesterday", "tomorrow" or "".
func relativeDay(t, now time.Time) string {
	y1, m1, d1 := t.Date()
	y2, m2, d2 := now.Date()
	a := time.Date(y1, m1, d1, 0, 0, 0, 0, time.UTC)
	b := time.Date(y2, m2, d2, 0, 0, 0, 0, time.UTC)
	switch int(a.Sub(b).Hours() / 24) {
	case 0:
		return "today"
	case -1:
		return "yesterday"
	case 1:
		return "tomorrow"
	}
	return ""
}

func ago(t, now time.Time) string {
	d := now.Sub(t)
	future := d < 0
	if future {
		d = -d
	}
	var n int
	var unit string
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		n, unit = int(d/time.Minute), "minute"
	case d < 24*time.Hour:
		n, unit = int(d/time.Hour), "hour"
	case d < 30*24*time.Hour:
		n, unit = int(d/(24*time.Hour)), "day"
	case d < 365*24*time.Hour:
		n, unit = int(d/(30*24*time.Hour)), "month"
	default:
		n, unit = int(d/(365*24*time.Hour)), "year"
	}
	s := strconv.Itoa(n) + " " + unit
	if n != 1 {
		s += "s"
	}
	if future {
		return "in " + s
	}
	return s + " ago"
}

func ordinal(d int) string {
	s := strconv.Itoa(d)
	switch {
	case d%100 >= 11 && d%100 <= 13:
		return s + "th"
	case d%10 == 1:
		return s + "st"
	case d%10 == 2:
		return s + "nd"
	case d%10 == 3:
		return s + "rd"
	}
	return s + "th"
}

// tsSeconds parses a Slack ts ("1700000000.000100", number or quoted).
func tsSeconds(raw []byte) int64 {
	if len(raw) == 0 {
		return 0
	}
	s := strings.Trim(string(raw), `"`)
	if i := strings.IndexByte(s, '.'); i >= 0 {
		s = s[:i]
	}
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

// videoPoster is the poster VideoControlsOverlay draws, thumb_video_ts ??
// thumb_video: Slack's code uses thumb_video_ts as an image URL (the API
// docs call it a timestamp), so it's taken only when it's an https URL.
func videoPoster(f *slack.File) string {
	if u, err := url.Parse(strings.TrimSpace(f.ThumbVideoTS)); err == nil && strings.EqualFold(u.Scheme, "https") && u.Host != "" {
		return strings.TrimSpace(f.ThumbVideoTS)
	}
	return f.ThumbVideo
}
