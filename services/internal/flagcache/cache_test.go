package flagcache

import (
	"testing"
)

func TestCacheFailsClosedWhenEventStreamIsStale(t *testing.T) {
	c := New()
	if !c.put(Flag{BankID: "BANKA", Status: Healthy, Seq: 1}, "snapshot", 0) {
		t.Fatal("initial flag was not stored")
	}
	if _, ok := c.Get("BANKA"); ok {
		t.Fatal("cache should not route before a successful snapshot")
	}
	changed := c.Changed()
	c.setFresh(true)
	if _, ok := c.Get("BANKA"); !ok {
		t.Fatal("fresh cache should return the flag")
	}
	select {
	case <-changed:
	default:
		t.Fatal("freshness change did not notify waiters")
	}
	c.setFresh(false)
	if _, ok := c.Get("BANKA"); ok {
		t.Fatal("stale cache must not be used for routing")
	}
}
