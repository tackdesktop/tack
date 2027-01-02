package composer

import (
	"context"
	"image/color"
	"log"
	"math"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/uipref"
)

// visit is the link of the bar of a channel joined for a while ("Join…").
type visit struct {
	link    widget.Clickable
	staying bool // it is being joined for good
}

// visitBar is ContextBarTemporaryChannelContent: the channel was joined for a while, and its
// link joins it for good.
func (c *Composer) visitBar(gtx layout.Context) layout.Dimensions {
	a := c.api.a
	if a == nil {
		return layout.Dimensions{}
	}
	now := time.Now()
	until := time.Unix(a.TempExpiry(c.ch), 0).In(now.Location())
	if !until.After(now) {
		return layout.Dimensions{}
	}
	nextMinute(gtx, now)
	fill := color.NRGBA{R: 0xe8, G: 0x91, B: 0x2d, A: 0x1a} // .p-context_bar_v2--yellow
	if c.h.Theme().Dark {
		fill.A = 0x1f
	}
	for c.visit.link.Clicked(gtx) {
		c.stay()
	}
	return c.barOn(gtx, fill, "hourglass", visitText(until, now, uipref.Get().Time24), &c.visit.link, nil)
}

func visitText(until, now time.Time, h24 bool) []i18n.Part {
	switch {
	case sameDate(until, now):
		return messagesNS.RT("Your temporary membership expires at {expirationEndTime}. <link>Want to stay?</link>",
			"expirationEndTime", i18n.Time(i18n.Locale(), until, h24, false))
	case sameDate(until, now.AddDate(0, 0, 1)):
		return messagesNS.RT("Your temporary membership expires tomorrow. <link>Want to stay?</link>")
	}
	y, m, d := now.Date()
	days := int(math.Round(time.Date(until.Year(), until.Month(), until.Day(), 0, 0, 0, 0, time.UTC).Sub(time.Date(y, m, d, 0, 0, 0, 0, time.UTC)).Hours() / 24))
	return messagesNS.RT("Your temporary membership expires in {daysUntil} days. <link>Want to stay?</link>", "daysUntil", days)
}

// stay joins the channel for good.
func (c *Composer) stay() {
	a, ch := c.api.a, c.ch
	if c.visit.staying {
		return
	}
	c.visit.staying = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err := a.Join(ctx, ch)
		c.later(func() {
			if c.visit.staying = false; err != nil {
				log.Printf("composer: conversations.join: %v", err) // in the background, as in Slack
			}
			c.h.Invalidate()
		})
	}()
}
