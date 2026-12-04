package livetemplate_test

import (
	"context"
	"log"
	"net/http"
	"sync"

	"github.com/livetemplate/livetemplate"
)

type Price struct {
	Symbol string
	Value  float64
}

// Feed sends each price to every open page. Code outside livetemplate calls
// Publish: a ticker, a webhook, a database change feed.
type Feed struct {
	mu   sync.Mutex
	subs map[chan Price]struct{}
}

func NewFeed() *Feed { return &Feed{subs: map[chan Price]struct{}{}} }

// Subscribe gives one page its own channel and removes it when the page
// closes, which ends ctx.
func (f *Feed) Subscribe(ctx context.Context) (<-chan Price, error) {
	ch := make(chan Price, 16)
	f.mu.Lock()
	f.subs[ch] = struct{}{}
	f.mu.Unlock()
	go func() {
		<-ctx.Done()
		f.mu.Lock()
		delete(f.subs, ch)
		f.mu.Unlock()
	}()
	return ch, nil
}

// Publish sends p to every page. A page whose channel is full misses p
// instead of slowing the others down.
func (f *Feed) Publish(p Price) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for ch := range f.subs {
		select {
		case ch <- p:
		default:
		}
	}
}

type PricesState struct {
	Prices map[string]float64
}

type PricesController struct {
	feed *Feed
}

func (c *PricesController) Mount(s PricesState, ctx *livetemplate.Context) (PricesState, error) {
	livetemplate.Stream(ctx, "prices", c.feed.Subscribe, func(s PricesState, p Price) (PricesState, error) {
		s.Prices[p.Symbol] = p.Value
		return s, nil
	})
	return s, nil
}

func ExampleStream() {
	tmpl, err := livetemplate.New("prices")
	if err != nil {
		log.Fatal(err)
	}
	if _, err := tmpl.Parse(`<ul>{{range $sym, $v := .Prices}}<li>{{$sym}}: {{$v}}</li>{{end}}</ul>`); err != nil {
		log.Fatal(err)
	}

	feed := NewFeed()
	h := tmpl.Handle(&PricesController{feed: feed},
		livetemplate.AsState(&PricesState{Prices: map[string]float64{}}))
	http.Handle("/prices", h)

	// Anywhere in the app: every open /prices page re-renders.
	feed.Publish(Price{Symbol: "ACME", Value: 12.5})
}
