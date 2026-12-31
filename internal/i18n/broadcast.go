package i18n

var nsBroadcast = NS("broadcast_keywords")

// Broadcast is a broadcast keyword as it is written for the viewer, Slack's
// getBroadcastKeywordName: "here" is "aqui" in Portuguese. What is sent is the
// keyword itself.
func Broadcast(keyword string) string {
	switch keyword {
	case "here", "channel", "everyone":
		return nsBroadcast.T(keyword)
	}
	return keyword
}
