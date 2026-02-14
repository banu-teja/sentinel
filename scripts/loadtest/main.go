// Package main provides a gRPC load test for the Sentinel rate limiter.
// Usage: go run scripts/loadtest/main.go -addr localhost:50051 -rps 1000 -duration 10s
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	ratelimitv1 "github.com/banu-teja/sentinel/gen/go/v1"
)

func main() {
	addr := flag.String("addr", "localhost:50051", "Sentinel gRPC address")
	rps := flag.Int("rps", 500, "Target requests per second")
	duration := flag.Duration("duration", 10*time.Second, "Test duration")
	concurrency := flag.Int("concurrency", 50, "Number of concurrent workers")
	descriptor := flag.String("descriptor", "api_default", "Rate limit descriptor to test")
	uniqueKeys := flag.Int("keys", 100, "Number of unique user keys")
	scenario := flag.String("scenario", "steady", "Test scenario: steady, burst, ddos")
	flag.Parse()

	fmt.Println("╔══════════════════════════════════════════════════════════════╗")
	fmt.Println("║              Sentinel Load Test                             ║")
	fmt.Println("╠══════════════════════════════════════════════════════════════╣")
	fmt.Printf("║  Target:      %s\n", *addr)
	fmt.Printf("║  Scenario:    %s\n", *scenario)
	fmt.Printf("║  RPS:         %d\n", *rps)
	fmt.Printf("║  Duration:    %s\n", *duration)
	fmt.Printf("║  Concurrency: %d\n", *concurrency)
	fmt.Printf("║  Descriptor:  %s\n", *descriptor)
	fmt.Printf("║  Unique Keys: %d\n", *uniqueKeys)
	fmt.Println("╚══════════════════════════════════════════════════════════════╝")
	fmt.Println()

	// Connect to Sentinel
	conn, err := grpc.NewClient(*addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		log.Fatalf("Failed to connect: %v", err)
	}
	defer conn.Close()

	client := ratelimitv1.NewRateLimitServiceClient(conn)

	// Verify connection
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	resp, err := client.ShouldAllow(ctx, &ratelimitv1.ShouldAllowRequest{
		Key:             "health-check",
		Descriptor_:     *descriptor,
		TokensRequested: 1,
	})
	cancel()
	if err != nil {
		log.Fatalf("Connection test failed: %v", err)
	}
	fmt.Printf("✓ Connection verified (allowed=%v, remaining=%d)\n\n", resp.Allowed, resp.RemainingTokens)

	// Run the selected scenario
	switch *scenario {
	case "steady":
		runSteadyState(client, *rps, *duration, *concurrency, *descriptor, *uniqueKeys)
	case "burst":
		runBurst(client, *rps, *duration, *concurrency, *descriptor, *uniqueKeys)
	case "ddos":
		runDDoS(client, *rps, *duration, *concurrency, *descriptor)
	default:
		log.Fatalf("Unknown scenario: %s", *scenario)
	}
}

// Stats tracks per-request metrics.
type Stats struct {
	mu        sync.Mutex
	latencies []time.Duration
	allowed   atomic.Int64
	denied    atomic.Int64
	errors    atomic.Int64
	total     atomic.Int64
}

func newStats() *Stats {
	return &Stats{
		latencies: make([]time.Duration, 0, 100000),
	}
}

func (s *Stats) record(latency time.Duration, allowed bool, err error) {
	s.total.Add(1)
	if err != nil {
		s.errors.Add(1)
		return
	}
	if allowed {
		s.allowed.Add(1)
	} else {
		s.denied.Add(1)
	}
	s.mu.Lock()
	s.latencies = append(s.latencies, latency)
	s.mu.Unlock()
}

func (s *Stats) print(elapsed time.Duration) {
	s.mu.Lock()
	latencies := make([]time.Duration, len(s.latencies))
	copy(latencies, s.latencies)
	s.mu.Unlock()

	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })

	total := s.total.Load()
	allowed := s.allowed.Load()
	denied := s.denied.Load()
	errors := s.errors.Load()
	actualRPS := float64(total) / elapsed.Seconds()

	fmt.Println()
	fmt.Println("╔══════════════════════════════════════════════════════════════╗")
	fmt.Println("║                      RESULTS                               ║")
	fmt.Println("╠══════════════════════════════════════════════════════════════╣")
	fmt.Printf("║  Total Requests:  %d\n", total)
	fmt.Printf("║  Actual RPS:      %.0f\n", actualRPS)
	fmt.Printf("║  Allowed:         %d (%.1f%%)\n", allowed, pct(allowed, total))
	fmt.Printf("║  Denied:          %d (%.1f%%)\n", denied, pct(denied, total))
	fmt.Printf("║  Errors:          %d (%.1f%%)\n", errors, pct(errors, total))
	fmt.Println("║")

	if len(latencies) > 0 {
		fmt.Println("║  Latency:")
		fmt.Printf("║    Min:           %v\n", latencies[0])
		fmt.Printf("║    Median (p50):  %v\n", percentile(latencies, 0.50))
		fmt.Printf("║    p90:           %v\n", percentile(latencies, 0.90))
		fmt.Printf("║    p95:           %v\n", percentile(latencies, 0.95))
		fmt.Printf("║    p99:           %v\n", percentile(latencies, 0.99))
		fmt.Printf("║    Max:           %v\n", latencies[len(latencies)-1])

		// Check SLA
		p99 := percentile(latencies, 0.99)
		if p99 < 5*time.Millisecond {
			fmt.Printf("║\n║  ✅ SLA MET: p99 = %v (< 5ms target)\n", p99)
		} else {
			fmt.Printf("║\n║  ❌ SLA MISSED: p99 = %v (> 5ms target)\n", p99)
		}
	}
	fmt.Println("╚══════════════════════════════════════════════════════════════╝")
}

func runSteadyState(client ratelimitv1.RateLimitServiceClient, rps int, duration time.Duration, concurrency int, descriptor string, uniqueKeys int) {
	fmt.Printf("▶ Running steady-state: %d RPS for %s\n", rps, duration)
	fmt.Println("  (Each dot = 100 requests)")
	fmt.Print("  ")

	stats := newStats()
	interval := time.Second / time.Duration(rps)

	ctx, cancel := context.WithTimeout(context.Background(), duration)
	defer cancel()

	// Semaphore for concurrency control
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	start := time.Now()
	count := int64(0)

	for {
		select {
		case <-ctx.Done():
			wg.Wait()
			stats.print(time.Since(start))
			return
		case <-ticker.C:
			sem <- struct{}{}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { <-sem }()

				key := fmt.Sprintf("user-%d", rand.Intn(uniqueKeys))
				sendRequest(ctx, client, key, descriptor, stats)

				n := atomic.AddInt64(&count, 1)
				if n%100 == 0 {
					fmt.Print(".")
				}
			}()
		}
	}
}

func runBurst(client ratelimitv1.RateLimitServiceClient, baseRPS int, duration time.Duration, concurrency int, descriptor string, uniqueKeys int) {
	// Phase 1: Normal (3s) → Phase 2: 5x burst (4s) → Phase 3: Normal (3s)
	fmt.Printf("▶ Running burst test: %d → %d → %d RPS\n", baseRPS, baseRPS*5, baseRPS)

	stats := newStats()
	start := time.Now()

	phases := []struct {
		name     string
		rps      int
		duration time.Duration
	}{
		{"Warmup", baseRPS, 3 * time.Second},
		{"BURST", baseRPS * 5, 4 * time.Second},
		{"Cooldown", baseRPS, 3 * time.Second},
	}

	for _, phase := range phases {
		fmt.Printf("\n  ► Phase: %s (%d RPS for %s)\n  ", phase.name, phase.rps, phase.duration)

		ctx, cancel := context.WithTimeout(context.Background(), phase.duration)
		interval := time.Second / time.Duration(phase.rps)
		sem := make(chan struct{}, concurrency)
		var wg sync.WaitGroup

		ticker := time.NewTicker(interval)
		count := int64(0)

	loop:
		for {
			select {
			case <-ctx.Done():
				break loop
			case <-ticker.C:
				sem <- struct{}{}
				wg.Add(1)
				go func() {
					defer wg.Done()
					defer func() { <-sem }()
					key := fmt.Sprintf("user-%d", rand.Intn(uniqueKeys))
					sendRequest(ctx, client, key, descriptor, stats)
					n := atomic.AddInt64(&count, 1)
					if n%100 == 0 {
						fmt.Print(".")
					}
				}()
			}
		}

		ticker.Stop()
		wg.Wait()
		cancel()
	}

	stats.print(time.Since(start))
}

func runDDoS(client ratelimitv1.RateLimitServiceClient, rps int, duration time.Duration, concurrency int, descriptor string) {
	fmt.Printf("▶ Running DDoS simulation: %d RPS from single IP for %s\n", rps, duration)
	fmt.Println("  (Single attacker key — should see mostly denies)")
	fmt.Print("  ")

	stats := newStats()
	interval := time.Second / time.Duration(rps)

	ctx, cancel := context.WithTimeout(context.Background(), duration)
	defer cancel()

	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	start := time.Now()
	count := int64(0)

	for {
		select {
		case <-ctx.Done():
			wg.Wait()
			stats.print(time.Since(start))
			return
		case <-ticker.C:
			sem <- struct{}{}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { <-sem }()

				// Single attacker IP
				sendRequest(ctx, client, "attacker-192.168.1.100", descriptor, stats)

				n := atomic.AddInt64(&count, 1)
				if n%100 == 0 {
					fmt.Print(".")
				}
			}()
		}
	}
}

func sendRequest(ctx context.Context, client ratelimitv1.RateLimitServiceClient, key, descriptor string, stats *Stats) {
	start := time.Now()
	resp, err := client.ShouldAllow(ctx, &ratelimitv1.ShouldAllowRequest{
		Key:             key,
		Descriptor_:     descriptor,
		TokensRequested: 1,
	})
	latency := time.Since(start)

	if err != nil {
		stats.record(latency, false, err)
		return
	}
	stats.record(latency, resp.Allowed, nil)
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(float64(len(sorted)-1) * p)
	return sorted[idx]
}

func pct(n, total int64) float64 {
	if total == 0 {
		return 0
	}
	return float64(n) / float64(total) * 100
}

func init() {
	// Suppress unused import warning
	_ = os.Stdout
}
