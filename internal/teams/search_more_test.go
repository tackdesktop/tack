package teams

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

// What narrows a search goes to Teams, which would otherwise answer with
// messages that don't count.
func TestSearchText(t *testing.T) {
	b, _, _ := serveRemote(t)
	ch, _ := b.idOf(chatID)
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.FixedZone("", -3*3600))
	const from = "Extension_SkypeSpaces_ConversationPost_Extension_FromSkypeInternalId_String:"
	for want, a := range map[string]demo.Ask{
		"contrato": {Text: "contrato"},
		"(clientthreadid:" + chatID + ") AND contrato":                                      {Text: "contrato", In: []string{ch}},
		"(" + from + "8:orgid:ana)":                                                         {From: []string{b.userID("8:orgid:ana")}},
		"(" + from + b.tenant.Self + ")":                                                    {From: []string{demo.SelfID}},
		"sent >= 2026-12-01T03:00:00.000Z AND sent < 2026-12-02T03:00:00.000Z AND contrato": {Text: "contrato", Since: since, Until: since.AddDate(0, 0, 1)},
	} {
		if got, ok := b.searchText(a); !ok || got != want {
			t.Errorf("%+v: %q", a, got)
		}
	}
	if q, ok := b.searchText(demo.Ask{Text: "x", In: []string{"nenhum"}}); ok {
		t.Errorf("a channel that isn't there: %q", q)
	}
}

// manyHits answers searches with n messages, in the pages asked for.
type manyHits struct {
	*fakePage
	mu   sync.Mutex
	n    int
	from []int
}

func (p *manyHits) eval(ctx context.Context, expr string, out any) error {
	m := argsRe.FindStringSubmatch(expr)
	if m == nil || !strings.Contains(m[1], "/searchservice/") {
		return p.fakePage.eval(ctx, expr, out)
	}
	var a struct{ Requests []struct{ Body string } }
	_ = json.Unmarshal([]byte(m[1]), &a)
	var q struct {
		EntityRequests []struct{ From, Size int }
	}
	_ = json.Unmarshal([]byte(a.Requests[0].Body), &q)
	at := q.EntityRequests[0]
	p.mu.Lock()
	p.from = append(p.from, at.From)
	p.mu.Unlock()
	var hits []string
	for i := at.From; i < min(at.From+at.Size, p.n); i++ {
		hits = append(hits, fmt.Sprintf(`{"HitHighlightedSummary":"achado","Source":{"ClientThreadId":"%s","InternetMessageId":"%d","From":{"MRI":"8:orgid:ana"}}}`, chatID, 1600000000000+i*1000))
	}
	return json.Unmarshal([]byte(`{"results":[{"status":200,"body":{"EntitySets":[{"ResultSets":[{"Results":[`+strings.Join(hits, ",")+`]}]}]}}]}`), out)
}

func TestSearchBringsMoreThanAPage(t *testing.T) {
	for n, asked := range map[int]int{7: 1, 90: hitPages, 1000: hitPages} {
		b, p, call := serveRemote(t)
		many := &manyHits{fakePage: p, n: n}
		b.remote.page = many
		r := call("search.modules.messages", "query", "achado", "tack_rest", "1", "page", "1", "count", "20")
		total := int(r["pagination"].(map[string]any)["total_count"].(float64))
		if total != min(n, hitsPerPage*hitPages) || len(many.from) != asked {
			t.Errorf("%d of %d, with %d requests", total, n, len(many.from))
		}
	}
}
