package emoji

// common are the emoji people use the most, the most used first. They order
// what a word in the app's language finds (":rir"), where many emoji have the
// same word and nothing else tells them apart; a search by Slack's own names
// doesn't read it.
var common = []string{
	"joy", "heart", "rolling_on_the_floor_laughing", "+1", "sob", "pray", "tada", "kissing_heart", "heart_eyes", "blush",
	"smiling_face_with_3_hearts", "fire", "clap", "grin", "sweat_smile", "rocket", "white_check_mark", "eyes", "thinking_face", "raised_hands",
	"two_hearts", "pleading_face", "face_palm", "shrug", "face_with_rolling_eyes", "laughing", "hugging_face", "wink", "birthday", "slightly_smiling_face",
	"partying_face", "sunglasses", "ok_hand", "muscle", "sparkles", "100", "cry", "pensive", "handshake", "wave",
	"purple_heart", "sparkling_heart", "flushed", "yum", "smirk", "point_right", "heartpulse", "weary", "rose", "blue_heart",
	"smiley", "rage", "bouquet", "stuck_out_tongue_winking_eye", "see_no_evil", "crossed_fingers", "smile", "drooling_face", "zany_face", "grinning",
	"kiss", "skull", "point_down", "broken_heart", "relieved", "star-struck", "upside_down_face", "grimacing", "scream", "sleeping",
	"face_with_hand_over_mouth", "neutral_face", "unamused", "innocent", "cherry_blossom", "notes", "v", "confetti_ball", "hot_face", "disappointed",
	"green_heart", "sunny", "black_heart", "moneybag", "crown", "gift", "boom", "raising_hand", "expressionless", "point_left",
	"hankey", "coffee", "warning", "x", "exclamation", "question", "bulb", "memo", "calendar", "email",
	"rotating_light", "bug", "computer", "beer", "beers", "pizza", "star", "rainbow", "yellow_heart", "palm_tree", "zap",
}

var commonAt = func() map[string]int {
	m := make(map[string]int, len(common))
	for i, n := range common {
		m[n] = i
	}
	return m
}()

// Seldom is how little the standard emoji of that primary name is used: 0 for
// the most used one, 1 for any that isn't among the common ones.
func Seldom(name string) float64 {
	if i, ok := commonAt[name]; ok {
		return float64(i) / float64(len(common))
	}
	return 1
}
