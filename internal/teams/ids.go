package teams

import (
	"crypto/sha256"
	"encoding/base32"
	"fmt"
	"strconv"
	"strings"

	"github.com/some-du6e/clack/internal/fakeslack"
)

// slackID is a stable Slack-looking id for a Teams one: prefix plus ten
// characters of its hash.
func slackID(prefix, teamsID string) string {
	h := sha256.Sum256([]byte(teamsID))
	return prefix + base32.StdEncoding.EncodeToString(h[:])[:10]
}

func (b *Bridge) userID(mri string) string {
	if mri == b.tenant.Self {
		return fakeslack.SelfID
	}
	return slackID("U", mri)
}

// slackTS is a Teams message id (ms epoch) as a Slack ts.
func slackTS(id string) (string, error) {
	ms, err := strconv.ParseInt(id, 10, 64)
	if err != nil || ms <= 0 {
		return "", fmt.Errorf("teams: message id %q is not a time", id)
	}
	return fmt.Sprintf("%d.%03d000", ms/1000, ms%1000), nil
}

// slug is a Teams channel name as a Slack channel name.
func slug(name string) string {
	fold := strings.NewReplacer("á", "a", "à", "a", "ã", "a", "â", "a", "é", "e", "ê", "e", "í", "i", "ó", "o", "ô", "o", "õ", "o", "ú", "u", "ü", "u", "ç", "c")
	var out strings.Builder
	dash := false
	for _, r := range fold.Replace(strings.ToLower(name)) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' {
			if dash && out.Len() > 0 {
				out.WriteByte('-')
			}
			dash = false
			out.WriteRune(r)
			continue
		}
		dash = true
	}
	return out.String()
}
