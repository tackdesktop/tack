package teams

import (
	"context"
	"errors"
	"log"
	"net"
	"time"
)

// Open signs in to the viewer's Teams through b and returns a bridge to it.
// It waits for the viewer to sign in, until ctx ends. Without write the
// bridge refuses whatever would change something in Teams.
func Open(ctx context.Context, br *Browser, write bool) (*Bridge, error) {
	r := &Remote{page: br, write: write}
	t, err := signIn(ctx, br, r)
	if err != nil {
		return nil, err
	}
	return attach(t, r, br), nil
}

// ErrShut is a sign-in window closed without signing in.
var ErrShut = errors.New("teams: a janela de login foi fechada")

func signIn(ctx context.Context, br *Browser, r *Remote) (Tenant, error) {
	begun := time.Now()
	start := begun
	var t Tenant
	told := br.first || br.Signing() // the window is up already
	loaded := told
	if br.first {
		log.Print("teams: primeiro uso, esperando o login na janela do navegador")
	}
	for {
		var err error
		if t, err = r.tenant(ctx); err == nil {
			break
		}
		if br.Shut() {
			br.first = false // the next time shows the window again
			return t, ErrShut
		}
		if !errors.Is(err, errSignIn) && !errors.Is(err, errNoPage) {
			// a page that is still loading or moving to the sign-in fails
			// in many ways; a service's refusal is an answer
			var st statusError
			if errors.As(err, &st) || br.Gone() {
				return t, err
			}
		}
		if errors.Is(err, errNoLoad) && ctx.Value(openingKey{}) != nil && time.Since(begun) > 6*time.Second {
			return t, err // no way to Teams: who has a list to show says so, and tries again
		}
		if !loaded && errors.Is(err, errSignIn) && time.Since(start) > 3*time.Second {
			log.Print("teams: a sessão venceu, renovando")
			loaded, start = br.Load(ctx) == nil, time.Now()
		}
		// Teams web signs in by itself while the account's session holds
		if !told && time.Since(start) > 15*time.Second {
			told = true
			log.Print("teams: esperando o login na janela do navegador")
			if err := br.Reveal(ctx); err != nil {
				log.Printf("teams: mostrar o navegador: %v", err)
			}
		}
		select {
		case <-ctx.Done():
			return t, errors.New(tr("o login do Teams não foi concluído a tempo"))
		case <-time.After(pause(time.Since(begun))):
		}
	}
	channels, hidden, places := 0, 0, 0
	for _, tm := range t.Teams {
		channels += len(tm.Channels)
		for _, c := range tm.Channels {
			if c.Hidden {
				hidden++
			}
		}
		if tm.Rights.Add {
			places++
		}
	}
	log.Printf("teams: conectado, %d times, %d canais (%d escondidos; cria em %d times), %d chats, %d pessoas, em %s", len(t.Teams), channels, hidden, places, len(t.Chats), len(t.Users), time.Since(begun).Round(time.Millisecond))
	if told || loaded { // the page went to Teams web
		if err := br.Park(ctx); err != nil {
			log.Printf("teams: minimizar o navegador: %v", err)
		}
	}
	return t, nil
}

// pause is short while the page is only starting.
func pause(waited time.Duration) time.Duration {
	if waited < 3*time.Second {
		return 60 * time.Millisecond
	}
	return 500 * time.Millisecond
}

// Signing reports whether the window is up for the viewer to sign in.
func (b *Browser) Signing() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.signing
}

// Gone reports whether the browser ended.
func (b *Browser) Gone() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.dead != nil
}

// Listen is a loopback listener for Serve.
func Listen() (net.Listener, error) { return net.Listen("tcp", "127.0.0.1:0") }
