package teams

import (
	"fmt"
	"regexp"
	"strings"
)

// Teams' calling service takes session descriptions in a dialect of its own
// (application/sdp-ngc-1.0). A call here is one audio line: the other lines
// of an offer are answered as refused, and an answer's are dropped.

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

const mostCandidates = 12 // Teams refuses an answer with many more

// teamsSDP is our description as Teams takes it. direct lists our own
// addresses, for a call straight to someone; the service's own mixer needs
// none. offer, when we are answering, is what Teams sent.
func teamsSDP(local string, direct bool, offer string) (string, error) {
	d := readSDP(local)
	m, ok := d.audio()
	pt := m.opus()
	if !ok || pt == "" || d.get(m, "ice-ufrag") == "" || d.get(m, "fingerprint") == "" {
		return "", errNoAudio
	}
	ssrc, cname := "", "clack"
	for _, v := range m.all("ssrc") {
		id, rest, _ := strings.Cut(v, " ")
		ssrc = id
		if c, ok := strings.CutPrefix(rest, "cname:"); ok {
			cname = c
		}
	}
	mid := d.get(m, "mid")
	port, addr, cands := "1234", "10.10.10.10", []string{"1755259772 1 UDP 2122197247 10.10.10.10 1234 typ host"}
	if direct {
		cands = nil
		for _, c := range m.all("candidate") {
			f := strings.Fields(c)
			if len(f) < 8 || f[1] != "1" || !strings.EqualFold(f[2], "udp") || strings.HasSuffix(f[4], ".local") || len(cands) == mostCandidates {
				continue
			}
			f[2] = "UDP"
			t := strings.Join(f[:8], " ")
			for i := 8; i+1 < len(f); i += 2 {
				if f[i] == "raddr" || f[i] == "rport" {
					t += " " + f[i] + " " + f[i+1]
				}
			}
			if len(cands) == 0 || f[7] == "relay" { // where to send by default
				port, addr = f[5], f[4]
			}
			cands = append(cands, t)
		}
		if len(cands) == 0 {
			return "", errNoAudio
		}
	}
	family := "IP4"
	if strings.Contains(addr, ":") {
		family = "IP6"
	}
	out := []string{"v=0", "o=- 1657350853238584794 2 IN IP4 127.0.0.1", "s=-", "b=CT:4000", "t=0 0", "a=msid-semantic: WMS *", "a=group:BUNDLE " + mid}
	audio := []string{"m=audio " + port + " RTP/SAVP " + pt, "c=IN " + family + " " + addr, "a=x-signaling-fb:* x-message app recv:dsh"}
	if ssrc != "" {
		audio = append(audio, "a=x-ssrc-range:"+ssrc+"-"+ssrc)
	}
	audio = append(audio, "a=rtpmap:"+pt+" opus/48000/2", "a=fmtp:"+pt+" minptime=10;useinbandfec=1;maxplaybackrate=48000;sprop-maxcapturerate=48000",
		"a=rtcp:"+port, "a=setup:"+d.get(m, "setup"), "a=mid:"+mid, "a="+m.direction(), "a=ice-ufrag:"+d.get(m, "ice-ufrag"), "a=ice-pwd:"+d.get(m, "ice-pwd"),
		"a=fingerprint:"+d.get(m, "fingerprint"))
	for _, c := range cands {
		audio = append(audio, "a=candidate:"+c)
	}
	if ssrc != "" {
		audio = append(audio, "a=ssrc:"+ssrc+" cname:"+cname)
	}
	audio = append(audio, "a=label:main-audio", "a=rtcp-mux", "a=ptime:20")
	if offer == "" {
		out = append(out, audio...)
	} else {
		did := false
		for _, o := range readSDP(offer).media { // every line, in their order
			if o.kind == "audio" && !did {
				out, did = append(out, audio...), true
				continue
			}
			f := strings.Fields(o.head)
			if len(f) < 4 {
				return "", errNoAudio
			}
			out = append(out, fmt.Sprintf("%s 0 %s %s", f[0], f[2], f[3]), "c=IN IP4 0.0.0.0", "a=inactive")
			if v := o.all("mid"); len(v) > 0 {
				out = append(out, "a=mid:"+v[0])
			}
			if v := o.all("label"); len(v) > 0 {
				out = append(out, "a=label:"+v[0])
			}
		}
	}
	return strings.Join(out, "\r\n") + "\r\n", nil
}

// plainSDP is Teams' description as WebRTC takes it: its audio line alone.
// mid is ours, for an answer; an offer keeps its own.
func plainSDP(teams, mid string) (string, error) {
	d := readSDP(teams)
	m, ok := d.audio()
	pt := m.opus()
	f := strings.Fields(m.head)
	if !ok || pt == "" || len(f) < 4 || f[1] == "0" || d.get(m, "ice-ufrag") == "" || d.get(m, "fingerprint") == "" {
		return "", errNoAudio
	}
	setup := d.get(m, "setup")
	if setup == "" {
		setup = "actpass"
		if mid != "" {
			setup = "passive"
		}
	}
	if mid == "" {
		if mid = d.get(m, "mid"); mid == "" {
			mid = "0"
		}
	}
	out := []string{"v=0", "o=- 1 2 IN IP4 127.0.0.1", "s=-", "t=0 0", "a=group:BUNDLE " + mid, "a=msid-semantic: WMS *",
		"m=audio 9 UDP/TLS/RTP/SAVPF " + pt, "c=IN IP4 0.0.0.0", "a=rtpmap:" + pt + " opus/48000/2", "a=fmtp:" + pt + " minptime=10;useinbandfec=1",
		"a=setup:" + setup, "a=mid:" + mid, "a=" + m.direction(), "a=ice-ufrag:" + d.get(m, "ice-ufrag"), "a=ice-pwd:" + d.get(m, "ice-pwd"),
		"a=fingerprint:" + d.get(m, "fingerprint"), "a=rtcp-mux"}
	for _, c := range append(m.all("candidate"), m.all("x-candidate-ipv6")...) {
		if i := strings.Index(c, " MTURNID"); i > 0 {
			c = c[:i]
		}
		f := strings.Fields(c)
		if len(f) < 8 || f[1] != "1" || !strings.EqualFold(f[2], "udp") {
			continue
		}
		f[2] = "udp"
		out = append(out, "a=candidate:"+strings.Join(f, " "))
	}
	if r := d.get(sdpLine{attrs: m.attrs}, "x-ssrc-range"); r != "" {
		first, _, _ := strings.Cut(r, "-")
		out = append(out, "a=ssrc:"+first+" cname:teams", "a=ssrc:"+first+" msid:teams main-audio")
	}
	return strings.Join(out, "\r\n") + "\r\n", nil
}
