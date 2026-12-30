package teams

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/some-du6e/clack/internal/huddle"
)

// Teams' calling service takes session descriptions in a dialect of its own
// (application/sdp-ngc-1.0). A call here is one audio line, a line for the
// camera and one for the screen; between several people, also a line for each
// camera of theirs that shows (seats.go). Any other line of an offer is
// answered as refused.

type sdpLine struct {
	kind  string // audio, video, application
	head  string // the m= line
	attrs []string
}

type sdpText struct {
	session []string
	media   []sdpLine
}

func readSDP(s string) sdpText {
	var d sdpText
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if m, ok := strings.CutPrefix(l, "m="); ok {
			kind, _, _ := strings.Cut(m, " ")
			d.media = append(d.media, sdpLine{kind: kind, head: l})
		} else if n := len(d.media); n > 0 {
			d.media[n-1].attrs = append(d.media[n-1].attrs, l)
		} else {
			d.session = append(d.session, l)
		}
	}
	return d
}

func (d sdpText) audio() (sdpLine, bool) {
	for _, m := range d.media {
		if m.kind == "audio" {
			return m, true
		}
	}
	return sdpLine{}, false
}

// get is the first value of attribute name in the line, else the session's.
func (d sdpText) get(m sdpLine, name string) string {
	for _, l := range append(m.attrs[:len(m.attrs):len(m.attrs)], d.session...) {
		if v, ok := strings.CutPrefix(l, "a="+name+":"); ok {
			return v
		}
	}
	return ""
}

func (m sdpLine) all(name string) (out []string) {
	for _, l := range m.attrs {
		if v, ok := strings.CutPrefix(l, "a="+name+":"); ok {
			out = append(out, v)
		}
	}
	return out
}

func (m sdpLine) direction() string {
	for _, l := range m.attrs {
		switch l {
		case "a=sendrecv", "a=sendonly", "a=recvonly", "a=inactive":
			return l[2:]
		}
	}
	return "sendrecv"
}

var opusRe = regexp.MustCompile(`(?i)^(\d+) opus/48000/2$`)

func (m sdpLine) opus() string {
	for _, v := range m.all("rtpmap") {
		if x := opusRe.FindStringSubmatch(v); x != nil {
			return x[1]
		}
	}
	return ""
}

var redRe = regexp.MustCompile(`(?i)^(\d+) red/(8000|48000/2)$`)

// red is the line's number for packets that have the ones before them again,
// of Opus as opus. Teams' clients describe it at 8000, whatever is in it.
func (m sdpLine) red(opus string) string {
	for _, v := range m.all("rtpmap") {
		x := redRe.FindStringSubmatch(v)
		if x == nil || len(strings.Fields(m.head)) < 4 || !slices.Contains(strings.Fields(m.head)[3:], x[1]) {
			continue
		}
		for _, f := range m.all("fmtp") {
			if pt, of, _ := strings.Cut(f, " "); pt == x[1] && !strings.HasPrefix(of+"/", opus+"/") {
				return ""
			}
		}
		return x[1]
	}
	return ""
}

var h264Re = regexp.MustCompile(`(?i)^(\d+) h264/90000$`)

// h264 is the line's plain H.264, in the packetization every client takes.
func (m sdpLine) h264() string {
	best := ""
	for _, v := range m.all("rtpmap") {
		x := h264Re.FindStringSubmatch(v)
		if x == nil {
			continue
		}
		for _, f := range m.all("fmtp") {
			if pt, params, _ := strings.Cut(f, " "); pt == x[1] && strings.Contains(params, "packetization-mode=1") {
				if strings.Contains(strings.ToLower(params), "profile-level-id=42e0") {
					return x[1]
				}
				if best == "" {
					best = x[1]
				}
			}
		}
	}
	return best
}

func (m sdpLine) port() string {
	if f := strings.Fields(m.head); len(f) > 1 {
		return f[1]
	}
	return "0"
}

func (m sdpLine) sends() bool {
	d := m.direction()
	return m.port() != "0" && (d == "sendrecv" || d == "sendonly")
}

const (
	labelAudio  = "main-audio"
	labelCamera = "main-video"
	labelScreen = "applicationsharing-video"
	videoFormat = "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f"
)

// shapeLine is one line of the call as both sides count them: ours when it
// has a role here, else refused in every description.
type shapeLine struct {
	mid, kind, label, format string
	ours                     bool
	mixer                    bool // offered to the mixer, open from the start
	seat                     bool // brings someone else's camera
}

// callShape is the lines of a call, in the order its first offer set.
type callShape []shapeLine

// offered is the shape of an offer of ours.
func offered(m huddle.Mids) callShape {
	s := callShape{{mid: m.Audio, kind: "audio", label: labelAudio, ours: true}}
	if m.Camera == "" {
		return s
	}
	mixer := len(m.Seats) > 0
	s = append(s, shapeLine{mid: m.Camera, kind: "video", label: labelCamera, ours: true, mixer: mixer})
	for _, mid := range m.Seats {
		s = append(s, shapeLine{mid: mid, kind: "video", label: labelCamera, ours: true, mixer: true, seat: true})
	}
	return append(s, shapeLine{mid: m.Screen, kind: "video", label: labelScreen, ours: true, mixer: mixer})
}

// goesOn is the shape of an offer of the mixer's that goes on with the lines
// there are, in their places.
func (s callShape) goesOn(offer string) bool {
	media := readSDP(offer).media
	if len(s) < 2 || !s[1].mixer || len(media) < len(s) {
		return false
	}
	for i, l := range s {
		if media[i].kind != l.kind || len(media[i].all("x-multi-stream")) > 0 {
			return false
		}
		if v := media[i].all("label"); len(v) > 0 && v[0] != l.label {
			return false
		}
	}
	return true
}

// video reports lines for the viewer's camera and screen.
func (s callShape) video() bool { return s.mids().Camera != "" }

// shapeOf reads the shape of Teams' offer. video keeps its camera and screen
// lines; a line that stands for many people's, as a group's, isn't one.
func shapeOf(offer string, video bool) callShape {
	var s callShape
	have := map[string]bool{}
	for i, m := range readSDP(offer).media {
		l := shapeLine{kind: m.kind, mid: fmt.Sprintf("x%d", i)}
		if v := m.all("mid"); len(v) > 0 {
			l.mid = v[0]
		}
		if f := strings.Fields(m.head); len(f) > 3 {
			l.format = f[3]
		}
		label := ""
		if v := m.all("label"); len(v) > 0 {
			label = v[0]
		}
		l.label = label
		switch m.kind {
		case "audio":
			l.label = labelAudio
			l.ours = !have[labelAudio]
		case "video":
			if label == "" {
				l.label = labelCamera
			}
			l.ours = video && (l.label == labelCamera || l.label == labelScreen) && !have[l.label] && m.port() != "0" && m.h264() != "" && len(m.all("x-multi-stream")) == 0
		}
		have[l.label] = have[l.label] || l.ours
		s = append(s, l)
	}
	return s
}

func (s callShape) mids() (m huddle.Mids) {
	for _, l := range s {
		switch {
		case !l.ours:
		case l.label == labelAudio:
			m.Audio = l.mid
		case l.seat:
			m.Seats = append(m.Seats, l.mid)
		case l.label == labelCamera:
			m.Camera = l.mid
		case l.label == labelScreen:
			m.Screen = l.mid
		}
	}
	return m
}

// screenOn reports whether the other side shows their screen.
func (s callShape) screenOn(theirs string) bool {
	for i, m := range readSDP(theirs).media {
		if i < len(s) && s[i].ours && s[i].label == labelScreen && m.sends() {
			return true
		}
	}
	return false
}

// find is the line of d for l: by its mid, or as the only one of its kind.
func (d sdpText) find(l shapeLine) (sdpLine, bool) {
	for _, m := range d.media {
		if v := m.all("mid"); m.kind == l.kind && len(v) > 0 && v[0] == l.mid {
			return m, true
		}
	}
	if l.kind == "audio" {
		return d.audio()
	}
	return sdpLine{}, false
}

// refused reports a line of ours that their answer turned down.
func (s callShape) refused(answer, mid string) bool {
	media := readSDP(answer).media
	for i, l := range s {
		if l.mid == mid {
			return i >= len(media) || media[i].kind != l.kind || media[i].port() == "0" || media[i].h264() == ""
		}
	}
	return true
}

// both is what is left of our direction when theirs is known.
func both(ours, theirs string) string {
	send := (ours == "sendrecv" || ours == "sendonly") && (theirs == "sendrecv" || theirs == "recvonly")
	recv := (ours == "sendrecv" || ours == "recvonly") && (theirs == "sendrecv" || theirs == "sendonly")
	switch {
	case send && recv:
		return "sendrecv"
	case send:
		return "sendonly"
	case recv:
		return "recvonly"
	}
	return "inactive"
}

// addresses counts the ways a description offers, by kind, for the log: never
// the addresses themselves.
func addresses(sdp string) string {
	m, _ := readSDP(sdp).audio()
	n := map[string]int{}
	for _, c := range append(m.all("candidate"), m.all("x-candidate-ipv6")...) {
		f := strings.Fields(c)
		if len(f) < 8 || f[1] != "1" {
			continue
		}
		kind := strings.ToLower(f[7])
		if !strings.EqualFold(f[2], "udp") {
			kind += " tcp"
		} else if strings.Contains(f[4], ":") {
			kind += " v6"
		}
		n[kind]++
	}
	if len(n) == 0 {
		return "nenhum"
	}
	var out []string
	for _, k := range slices.Sorted(maps.Keys(n)) {
		out = append(out, fmt.Sprintf("%d %s", n[k], k))
	}
	return strings.Join(out, ", ")
}

const mostCandidates = 12 // Teams refuses an answer with many more

// chosen are the ways to us that a description has room for. The relays come
// last, and are the only ones that work from anywhere: virtual networks must
// not take their place.
func chosen(cands []string) []string {
	kind := func(c string) string { return strings.Fields(c)[7] }
	room := map[string]int{"relay": 0, "srflx": 0}
	for _, c := range cands {
		if n, ok := room[kind(c)]; ok {
			room[kind(c)] = min(n+1, 3)
		}
	}
	rest := mostCandidates - room["relay"] - room["srflx"]
	var out []string
	for _, c := range cands {
		n, kept := room[kind(c)]
		if !kept {
			n = rest
			rest--
		} else {
			room[kind(c)]--
		}
		if n > 0 {
			out = append(out, c)
		}
	}
	return out
}

// byTack reports a description that one of us made: our connections' names are
// sixteen letters, and their passwords thirty-two. The rest of what we write is
// as Teams' own have it.
func byTack(sdp string) bool {
	d := readSDP(sdp)
	m, _ := d.audio()
	name, pwd := d.get(m, "ice-ufrag"), d.get(m, "ice-pwd")
	return len(name) == 16 && len(pwd) == 32 && strings.IndexFunc(name+pwd, func(r rune) bool { return (r|0x20) < 'a' || (r|0x20) > 'z' }) < 0
}

// whose tells one device's descriptions from another's.
func whose(sdp string) string {
	d := readSDP(sdp)
	m, _ := d.audio()
	return d.get(m, "ice-ufrag") + " " + strings.ToLower(d.get(m, "fingerprint"))
}

// answeredBy says, for the log, how who picked up relates to who answered
// before that: with one device the connection could begin while it rings.
func answeredBy(sdp string, early map[string]bool) string {
	d := readSDP(sdp)
	m, _ := d.audio()
	known := "novo"
	if early[whose(sdp)] {
		known = "o mesmo"
	}
	return fmt.Sprintf("%d aparelhos responderam antes, quem atendeu é %s; setup %s", len(early), known, d.get(m, "setup"))
}

// teamsSDP is our description as Teams takes it. direct lists our own
// addresses, for a call straight to someone; the service's own mixer needs
// none. theirs is their last description: what we answer, or what they said
// before this offer of ours, "" for none.
func teamsSDP(local string, direct bool, shape callShape, theirs string, answer bool) (string, error) {
	d, other := readSDP(local), readSDP(theirs)
	m, ok := d.audio()
	pt := m.opus()
	if !ok || pt == "" || d.get(m, "ice-ufrag") == "" || d.get(m, "fingerprint") == "" {
		return "", errNoAudio
	}
	port, addr, cands := "1234", "10.10.10.10", []string{"1755259772 1 UDP 2122197247 10.10.10.10 1234 typ host"}
	if direct {
		cands = nil
		for _, c := range m.all("candidate") {
			f := strings.Fields(c)
			if len(f) < 8 || f[1] != "1" || !strings.EqualFold(f[2], "udp") || strings.HasSuffix(f[4], ".local") {
				continue
			}
			f[2] = "UDP"
			t := strings.Join(f[:8], " ")
			for i := 8; i+1 < len(f); i += 2 {
				if f[i] == "raddr" || f[i] == "rport" {
					t += " " + f[i] + " " + f[i+1]
				}
			}
			cands = append(cands, t)
		}
		cands = chosen(cands)
		for i, c := range cands {
			if f := strings.Fields(c); i == 0 || f[7] == "relay" { // where to send by default
				port, addr = f[5], f[4]
			}
		}
		if len(cands) == 0 {
			return "", errNoAudio
		}
	}
	family := "IP4"
	if strings.Contains(addr, ":") {
		family = "IP6"
	}
	var bundle, lines []string
	for i, l := range shape {
		mine, ok := d.find(l)
		if !ok || !l.ours || mine.port() == "0" {
			format := l.format
			if format == "" {
				format = map[string]string{"audio": "0", "video": "34"}[l.kind]
			}
			lines = append(lines, "m="+l.kind+" 0 RTP/SAVP "+orZero(format), "c=IN IP4 0.0.0.0", "a=inactive", "a=mid:"+l.mid)
			if l.label != "" {
				lines = append(lines, "a=label:"+l.label)
			}
			continue
		}
		bundle = append(bundle, l.mid)
		dir := mine.direction()
		if l.kind == "video" && len(mine.all("ssrc")) == 0 { // nothing to send, whatever it says
			dir = both(dir, "sendonly")
		}
		var their sdpLine // by its place: they may name the lines otherwise
		known := i < len(other.media) && other.media[i].kind == l.kind
		if known {
			their = other.media[i]
		}
		switch {
		case answer:
			dir = both(dir, their.direction())
		case l.mixer: // open from the start: what goes on them is told apart
		case l.label == labelScreen && (dir == "sendrecv" || dir == "sendonly"):
			dir = "sendonly" // one screen at a time: this takes the turn
		case l.label == labelCamera && dir == "sendonly":
			dir = "sendrecv" // theirs is welcome too
		case l.kind == "video" && dir == "recvonly" && !(known && their.sends()):
			dir = "inactive" // ready for theirs, which isn't on
		}
		ssrc, cname := "", "clack"
		for _, v := range mine.all("ssrc") {
			id, rest, _ := strings.Cut(v, " ")
			ssrc = id
			if c, ok := strings.CutPrefix(rest, "cname:"); ok {
				cname = c
			}
		}
		if l.kind == "audio" {
			formats := pt
			if red := mine.red(pt); red != "" {
				formats += " " + red
			}
			lines = append(lines, "m=audio "+port+" RTP/SAVP "+formats, "c=IN "+family+" "+addr, "a=x-signaling-fb:* x-message app recv:dsh")
		} else {
			pt := mine.h264()
			if pt == "" {
				return "", errNoAudio
			}
			if ssrc == "" || dir == "recvonly" || dir == "inactive" {
				ssrc = "1" // nothing sent
			}
			lines = append(lines, "m=video "+port+" RTP/SAVP "+pt, "c=IN "+family+" "+addr, "a=x-signaling-fb:* x-message app send:src recv:src,vc")
		}
		if ssrc != "" {
			lines = append(lines, "a=x-ssrc-range:"+ssrc+"-"+ssrc)
		}
		if l.kind == "audio" {
			lines = append(lines, "a=rtpmap:"+pt+" opus/48000/2", "a=fmtp:"+pt+" minptime=10;useinbandfec=1;maxplaybackrate=48000;sprop-maxcapturerate=48000")
			if red := mine.red(pt); red != "" {
				lines = append(lines, "a=rtpmap:"+red+" RED/8000", "a=fmtp:"+red+" "+pt+"/"+pt)
			}
		} else {
			pt := mine.h264()
			lines = append(lines, "a=rtpmap:"+pt+" H264/90000", "a=fmtp:"+pt+" "+videoFormat)
			for _, fb := range videoFeedback {
				lines = append(lines, "a=rtcp-fb:* "+fb)
			}
		}
		lines = append(lines, "a=rtcp:"+port, "a=setup:"+d.get(m, "setup"), "a=mid:"+l.mid, "a="+dir, "a=ice-ufrag:"+d.get(m, "ice-ufrag"), "a=ice-pwd:"+d.get(m, "ice-pwd"),
			"a=fingerprint:"+d.get(m, "fingerprint"))
		if i == 0 || l.kind == "audio" { // the others go over the same connection
			for _, c := range cands {
				lines = append(lines, "a=candidate:"+c)
			}
		}
		if ssrc != "" {
			lines = append(lines, "a=ssrc:"+ssrc+" cname:"+cname)
		}
		lines = append(lines, "a=label:"+l.label, "a=rtcp-mux")
		if l.kind == "audio" {
			lines = append(lines, "a=ptime:20")
		}
	}
	out := append([]string{"v=0", "o=- 1657350853238584794 2 IN IP4 127.0.0.1", "s=-", "b=CT:4000", "t=0 0", "a=msid-semantic: WMS *", "a=group:BUNDLE " + strings.Join(bundle, " ")}, lines...)
	return strings.Join(out, "\r\n") + "\r\n", nil
}

func orZero(s string) string {
	if s == "" {
		return "0"
	}
	return s
}

var videoFeedback = []string{"goog-remb", "ccm fir", "nack", "nack pli"}

// plainSDP is Teams' description as WebRTC takes it: the lines that are
// ours. Teams names an answer's lines as it likes, so those go by their
// place. before is the call's shape so far, for an offer that changes it.
func plainSDP(teams string, shape callShape, answer bool, before ...shapeLine) (string, error) {
	known := map[string]bool{}
	for _, l := range before {
		known[l.mid] = known[l.mid] || l.ours
	}
	d := readSDP(teams)
	m, ok := d.audio()
	if !ok || m.opus() == "" || m.port() == "0" || d.get(m, "ice-ufrag") == "" || d.get(m, "fingerprint") == "" {
		return "", errNoAudio
	}
	setup := d.get(m, "setup")
	if setup == "" {
		setup = map[bool]string{true: "passive", false: "actpass"}[answer]
	}
	transport := []string{"a=setup:" + setup, "a=ice-ufrag:" + d.get(m, "ice-ufrag"), "a=ice-pwd:" + d.get(m, "ice-pwd"), "a=fingerprint:" + d.get(m, "fingerprint"), "a=rtcp-mux"}
	var bundle, lines []string
	for i, l := range shape {
		if !l.ours {
			continue
		}
		t := sdpLine{}
		switch {
		case l.kind == "audio":
			t = m
		case i < len(d.media) && d.media[i].kind == l.kind:
			t = d.media[i]
		}
		pt := t.opus()
		if l.kind == "video" {
			pt = t.h264()
		}
		if t.port() == "0" || pt == "" {
			lines = append(lines, "m=video 0 UDP/TLS/RTP/SAVPF 106", "c=IN IP4 0.0.0.0", "a=inactive", "a=mid:"+l.mid,
				"a=rtpmap:106 H264/90000", "a=fmtp:106 "+videoFormat) // the library refuses it all when a line's codec isn't described
			continue
		}
		bundle = append(bundle, l.mid)
		dir := t.direction()
		if l.seat && dir != "inactive" {
			dir = "sendonly"
		} else if l.kind == "video" && !l.mixer && !answer && !t.sends() {
			// Off for now. The library takes a line it knows down for good
			// when told so, and never receives on one it first saw as ours
			// alone to send on.
			if dir = "inactive"; known[l.mid] {
				dir = "recvonly"
			}
		}
		formats, red := pt, ""
		if l.kind == "audio" {
			if red = t.red(pt); red != "" {
				formats += " " + red
			}
		}
		lines = append(lines, "m="+l.kind+" 9 UDP/TLS/RTP/SAVPF "+formats, "c=IN IP4 0.0.0.0", "a=mid:"+l.mid, "a="+dir)
		if l.kind == "audio" {
			lines = append(lines, "a=rtpmap:"+pt+" opus/48000/2", "a=fmtp:"+pt+" minptime=10;useinbandfec=1")
			if red != "" {
				lines = append(lines, "a=rtpmap:"+red+" red/48000/2", "a=fmtp:"+red+" "+pt+"/"+pt)
			}
		} else {
			lines = append(lines, "a=rtpmap:"+pt+" H264/90000", "a=fmtp:"+pt+" "+videoFormat)
			for _, fb := range videoFeedback {
				lines = append(lines, "a=rtcp-fb:"+pt+" "+fb)
			}
		}
		lines = append(lines, transport...)
		if l.kind == "audio" {
			for _, c := range append(m.all("candidate"), m.all("x-candidate-ipv6")...) {
				if i := strings.Index(c, " MTURNID"); i > 0 {
					c = c[:i]
				}
				f := strings.Fields(c)
				if len(f) < 8 || f[1] != "1" || !strings.EqualFold(f[2], "udp") {
					continue
				}
				f[2] = "udp"
				lines = append(lines, "a=candidate:"+strings.Join(f, " "))
			}
		}
		first, _, _ := strings.Cut(sdpText{}.get(t, "x-ssrc-range"), "-")
		if v := t.all("ssrc"); first == "" && len(v) > 0 {
			first, _, _ = strings.Cut(v[0], " ")
		}
		if first != "" && first != "1" && (l.kind == "audio" || t.sends()) {
			lines = append(lines, "a=ssrc:"+first+" cname:teams", "a=ssrc:"+first+" msid:teams "+l.label)
		}
	}
	out := append([]string{"v=0", "o=- " + sessionOf(teams) + " 2 IN IP4 127.0.0.1", "s=-", "t=0 0", "a=group:BUNDLE " + strings.Join(bundle, " "), "a=msid-semantic: WMS *"}, lines...)
	return strings.Join(out, "\r\n") + "\r\n", nil
}

// sessionOf is the session's number in a description, which stays the same for
// as long as it is about one connection.
func sessionOf(sdp string) string {
	_, line, _ := strings.Cut("\n"+sdp, "\no=")
	if f := strings.Fields(line); len(f) > 1 {
		if n, err := strconv.ParseUint(f[1], 10, 63); err == nil {
			return strconv.FormatUint(n, 10)
		}
	}
	return "1"
}

// kinds are the call's kinds of media as its requests name them.
func kinds(camera, screen bool, theirs string) []string {
	k := []string{"Audio"}
	watching := false
	for _, m := range readSDP(theirs).media {
		if m.kind != "video" || !m.sends() {
			continue
		}
		if v := m.all("label"); len(v) > 0 && v[0] == labelScreen {
			watching = true
		} else {
			camera = true
		}
	}
	if camera {
		k = append(k, "Video")
	}
	switch {
	case screen:
		k = append(k, "ScreenSharer")
	case watching:
		k = append(k, "ScreenViewer")
	}
	return k
}
