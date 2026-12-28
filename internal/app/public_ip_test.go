package app

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"testing"
	"time"
)

func TestDashboardAddresses(t *testing.T) {
	address := func(name, value string) interfaceAddress {
		return interfaceAddress{name, netip.MustParseAddr(value)}
	}
	// The server of issue 3: a cloud machine behind NAT that also runs Docker.
	nat := []interfaceAddress{address("ens5", "172.31.7.144"), address("docker0", "172.17.0.1"), address("ens5", "fe80::1")}
	stats := SystemStats{}
	stats.fillAddresses(nat, nil, time.Now())
	if !slices.Equal(stats.IPv4, []string{"172.31.7.144"}) || !stats.IPv4Private || len(stats.IPv6) != 0 || stats.IPv6Private {
		t.Fatalf("NAT without an answer: %+v", stats)
	}
	stats.fillAddresses(nat, &publicIPLookup{address: "8.8.4.4", next: time.Now().Add(time.Hour)}, time.Now())
	if !slices.Equal(stats.IPv4, []string{"8.8.4.4"}) || stats.IPv4Private {
		t.Fatalf("NAT: %+v", stats)
	}
	// A public address of its own: nothing is asked and the private ones go.
	never := &publicIPLookup{fetch: func(context.Context) (string, error) { t.Error("asked for a known address"); return "", nil }}
	stats.fillAddresses([]interfaceAddress{address("eth0", "10.0.0.5"), address("eth0", "31.25.89.133"), address("eth0", "31.25.89.133"),
		address("eth0", "2a01:4f8::5"), address("eth0", "fd00::5"), address("Meta", "198.18.0.1")}, never, time.Now())
	if !slices.Equal(stats.IPv4, []string{"31.25.89.133"}) || !slices.Equal(stats.IPv6, []string{"2a01:4f8::5"}) || stats.IPv4Private || stats.IPv6Private {
		t.Fatalf("public: %+v", stats)
	}
}

func TestPublicIPLookupKeepsItsAnswer(t *testing.T) {
	calls := make(chan error, 1)
	answers := make(chan error, 3)
	lookup := &publicIPLookup{fetch: func(context.Context) (string, error) {
		calls <- nil
		if err := <-answers; err != nil {
			return "", err
		}
		return "8.8.8.8", nil
	}}
	done := func() {
		t.Helper()
		for range 200 {
			lookup.mu.Lock()
			asking := lookup.asking
			lookup.mu.Unlock()
			if !asking {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("the lookup did not end")
	}
	now := time.Now()
	if got := lookup.get(now); got != "" {
		t.Fatalf("first answer %q", got)
	}
	lookup.get(now) // one is already on its way
	<-calls
	answers <- nil
	done()
	if got := lookup.get(now); got != "8.8.8.8" {
		t.Fatalf("answer %q", got)
	}
	if got := lookup.get(now.Add(publicIPKeep + time.Minute)); got != "8.8.8.8" {
		t.Fatalf("stale answer %q", got)
	}
	<-calls
	answers <- errors.New("down")
	done()
	if got := lookup.get(now); got != "8.8.8.8" {
		t.Fatalf("a failed lookup dropped the answer: %q", got)
	}
	for body, ok := range map[string]bool{"8.8.8.8\n": true, "10.0.0.1": false, "<html>": false, "2a01::1": false} {
		if _, err := parsePublicIPv4(200, body); (err == nil) != ok {
			t.Errorf("%q: %v", body, err)
		}
	}
	if _, err := parsePublicIPv4(503, "8.8.8.8"); err == nil {
		t.Error("an error page was accepted")
	}
}
