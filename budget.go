package main

import (
	"errors"
	"sync"
)

// One counter shared by all branches of a draft. Costs are estimates from
// completed requests, not a provider-side billing limit.
type chainBudget struct {
	mu          sync.Mutex
	calls       int
	inflight    int
	limit, high float64
	unknown     bool
}

func (b *chainBudget) start(price *Price) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.calls >= 40 {
		return errors.New("chain_request_limit")
	}
	if b.limit > 0 {
		if price == nil || b.unknown {
			return errors.New("chain_cost_unknown")
		}
		if b.high >= b.limit {
			return errors.New("chain_cost_threshold")
		}
		if b.inflight > 0 {
			return errors.New("budgeted_chain_busy")
		}
	}
	if price == nil {
		b.unknown = true
	}
	b.calls++
	b.inflight++
	return nil
}
func (b *chainBudget) finish(previous float64, r *Report) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.inflight--
	b.high += 2 * (r.OffPeak - previous)
	if r.Unknown+r.UnknownCache > 0 {
		b.unknown = true
	}
}
func (b *chainBudget) summary(r *Report) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	r.ChainCalls = b.calls
	r.ChainEstimatedMaxUSD = nil
	if !b.unknown && b.inflight == 0 {
		cost := b.high
		r.ChainEstimatedMaxUSD = &cost
	}
}
