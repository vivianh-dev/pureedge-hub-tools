package main

import (
	"net"
	"testing"
	"time"
)

func TestDiscoveryDoesNotControlReassignedOrExpiredAddresses(t *testing.T) {
	n := &bulbNetwork{known: map[string]bool{"9877d506d8e8": true, "9877d506d58e": true}, ips: map[string]discoveredAddress{}}
	first, second := "9877d506d8e8", "9877d506d58e"
	ip := net.ParseIP("10.100.64.53")
	now := time.Now()
	n.learn(first, ip, now)
	if got := n.address(first, now); !got.Equal(ip) {
		t.Fatal("verified fixture has no control address")
	}
	n.learn(second, ip, now.Add(time.Second))
	if n.address(first, now.Add(time.Second)) != nil || !n.address(second, now.Add(time.Second)).Equal(ip) {
		t.Fatal("reassigned address still controls the previous fixture")
	}
	n.learn("aabbccddeeff", ip, now.Add(2*time.Second))
	if n.address(second, now.Add(2*time.Second)) != nil || n.address("aabbccddeeff", now.Add(2*time.Second)) != nil {
		t.Fatal("unassigned IP owner must invalidate the former owner's address without becoming controllable")
	}
	n.learn(first, ip, now.Add(3*time.Second))
	if n.address(first, now.Add(64*time.Second)) != nil {
		t.Fatal("expired discovery still enables control")
	}
}
