package sshmanager

import (
	"net"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
)

func TestParseForwardRule(t *testing.T) {
	tests := []struct {
		name    string
		rule    string
		want    *PortForwardRule
		wantErr bool
	}{
		{
			name: "standard port host:hostport",
			rule: "8080 localhost:80",
			want: &PortForwardRule{
				BindAddress: "localhost",
				BindPort:    "8080",
				Host:        "localhost",
				HostPort:    "80",
			},
			wantErr: false,
		},
		{
			name: "bind address specified",
			rule: "127.0.0.1:8080 localhost:80",
			want: &PortForwardRule{
				BindAddress: "127.0.0.1",
				BindPort:    "8080",
				Host:        "localhost",
				HostPort:    "80",
			},
			wantErr: false,
		},
		{
			name: "wildcard bind address",
			rule: "*:8080 google.com:443",
			want: &PortForwardRule{
				BindAddress: "0.0.0.0",
				BindPort:    "8080",
				Host:        "google.com",
				HostPort:    "443",
			},
			wantErr: false,
		},
		{
			name: "empty bind address (colon prefix)",
			rule: ":8080 localhost:80",
			want: &PortForwardRule{
				BindAddress: "localhost",
				BindPort:    "8080",
				Host:        "localhost",
				HostPort:    "80",
			},
			wantErr: false,
		},
		{
			name:    "invalid format",
			rule:    "8080",
			want:    nil,
			wantErr: true,
		},
		{
			name:    "invalid remote",
			rule:    "8080 localhost",
			want:    nil,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseForwardRule(tt.rule)
			if (err != nil) != tt.wantErr {
				t.Errorf("ParseForwardRule() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ParseForwardRule() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseDynamicForwardRule(t *testing.T) {
	tests := []struct {
		name    string
		rule    string
		want    *DynamicForwardRule
		wantErr bool
	}{
		{
			name: "port only",
			rule: "1080",
			want: &DynamicForwardRule{
				BindAddress: "localhost",
				BindPort:    "1080",
			},
			wantErr: false,
		},
		{
			name: "bind address:port",
			rule: "127.0.0.1:1080",
			want: &DynamicForwardRule{
				BindAddress: "127.0.0.1",
				BindPort:    "1080",
			},
			wantErr: false,
		},
		{
			name: "wildcard bind address",
			rule: "*:1080",
			want: &DynamicForwardRule{
				BindAddress: "0.0.0.0",
				BindPort:    "1080",
			},
			wantErr: false,
		},
		{
			name: "empty bind address (colon prefix)",
			rule: ":1080",
			want: &DynamicForwardRule{
				BindAddress: "localhost",
				BindPort:    "1080",
			},
			wantErr: false,
		},
		{
			name:    "empty rule",
			rule:    "",
			want:    nil,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseDynamicForwardRule(tt.rule)
			if (err != nil) != tt.wantErr {
				t.Errorf("ParseDynamicForwardRule() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ParseDynamicForwardRule() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSetupPortForwardingCleanupAndIdempotency(t *testing.T) {
	hostKey := "test-cleanup@127.0.0.1:22"
	cleanup1 := SetupPortForwarding(nil, "test-host", hostKey, "127.0.0.1:0 localhost:80", "", "127.0.0.1:0")
	if got := len(GetActiveTunnels()); got != 2 {
		cleanup1()
		t.Fatalf("expected 2 active tunnels, got %d", got)
	}

	cleanup1()
	if got := len(GetActiveTunnels()); got != 0 {
		t.Fatalf("expected 0 active tunnels after cleanup, got %d", got)
	}

	// Start a new tunnel for the same hostKey; calling cleanup1 again must not affect it.
	cleanup2 := SetupPortForwarding(nil, "test-host", hostKey, "127.0.0.1:0 localhost:80", "", "")
	defer cleanup2()

	cleanup1()
	if got := len(GetActiveTunnels()); got != 1 {
		t.Fatalf("expected stale cleanup1 not to remove cleanup2's tunnel, got %d", got)
	}
}

func TestSetupPortForwardingConcurrentReserve(t *testing.T) {
	hostKey := "test-concurrent@127.0.0.1:22"
	const workers = 10
	cleanups := make([]func(), workers)

	var wg sync.WaitGroup
	wg.Add(workers)
	for i := range workers {
		go func(idx int) {
			defer wg.Done()
			cleanups[idx] = SetupPortForwarding(nil, "test-host", hostKey, "127.0.0.1:0 localhost:80", "", "")
		}(i)
	}
	wg.Wait()

	if got := len(GetActiveTunnels()); got != 1 {
		for _, fn := range cleanups {
			fn()
		}
		t.Fatalf("expected exactly 1 active tunnel across concurrent setups, got %d", got)
	}

	for _, fn := range cleanups {
		fn()
	}
	if got := len(GetActiveTunnels()); got != 0 {
		t.Fatalf("expected 0 active tunnels after all cleanups, got %d", got)
	}
}

func TestSetupPortForwardingAllFailedCleansReservation(t *testing.T) {
	// Occupy a local port so SetupPortForwarding fails to bind it.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}
	occupiedAddr := ln.Addr().String()

	hostKey := "test-failed-bind@127.0.0.1:22"
	cleanup1 := SetupPortForwarding(nil, "test-host", hostKey, occupiedAddr+" localhost:80", "", "")
	if globalTunnelRegistry.HasTunnels(hostKey) {
		ln.Close()
		cleanup1()
		t.Fatal("expected reservation to be removed when all forwards fail to bind")
	}

	// Free the port and retry: should now succeed.
	ln.Close()
	cleanup2 := SetupPortForwarding(nil, "test-host", hostKey, occupiedAddr+" localhost:80", "", "")
	defer cleanup2()

	if !globalTunnelRegistry.HasTunnels(hostKey) {
		t.Fatal("expected retry SetupPortForwarding to succeed after port freed")
	}
	// Old no-op cleanup must not tear down new tunnel.
	cleanup1()
	if !globalTunnelRegistry.HasTunnels(hostKey) {
		t.Fatal("expected failed cleanup1 not to remove active tunnel")
	}
}

func TestPooledClientAddCloserFunc(t *testing.T) {
	p := &PooledClient{Refs: 1}
	var called atomic.Int32
	p.AddCloserFunc(func() {
		called.Add(1)
	})

	// Simulate cloned tab sharing the PooledClient.
	p.AddRef()
	p.Release()
	if got := called.Load(); got != 0 {
		t.Fatalf("expected closer not to run while Refs > 0, got %d", got)
	}

	// Last ref released: closer runs once.
	p.Release()
	if got := called.Load(); got != 1 {
		t.Fatalf("expected closer to run once when last ref released, got %d", got)
	}

	// Extra release must not run closer again.
	p.Release()
	if got := called.Load(); got != 1 {
		t.Fatalf("expected closer not to run again, got %d", got)
	}

	// Adding a closer to an already-closed PooledClient runs it immediately.
	var lateCalled atomic.Int32
	p.AddCloserFunc(func() {
		lateCalled.Add(1)
	})
	if got := lateCalled.Load(); got != 1 {
		t.Fatalf("expected late closer to run immediately on closed PooledClient, got %d", got)
	}
}
