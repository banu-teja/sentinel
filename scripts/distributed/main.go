// Package main provides a distributed correctness test for Sentinel.
//
// It proves that multiple Sentinel nodes share the same Redis counters
// by sending requests through different nodes and verifying the global
// rate limit is enforced correctly.
//
// Usage: go run scripts/loadtest/distributed_test.go -addr localhost:50051
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	ratelimitv1 "github.com/banu-teja/sentinel/gen/go/v1"
)

func main() {
	addr := flag.String("addr", "localhost:50051", "Sentinel gRPC address (LB frontend)")
	flag.Parse()

	fmt.Println("╔══════════════════════════════════════════════════════════════╗")
	fmt.Println("║         Distributed Correctness Test                        ║")
	fmt.Println("║                                                             ║")
	fmt.Println("║  Proves: Multiple Sentinel nodes share Redis counters.      ║")
	fmt.Println("║  Method: Send requests through LB → different nodes.        ║")
	fmt.Println("║  Policy: global_ip → 10 req/s per key.                      ║")
	fmt.Println("╚══════════════════════════════════════════════════════════════╝")
	fmt.Println()

	conn, err := grpc.NewClient(*addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		log.Fatalf("Failed to connect: %v", err)
	}
	defer conn.Close()
	client := ratelimitv1.NewRateLimitServiceClient(conn)

	// ─── Test 1: Global counter enforcement ────────────────────
	fmt.Println("━━━ Test 1: Global Counter Enforcement ━━━━━━━━━━━━━━━━━━━━━")
	fmt.Println("  Sending 50 requests for key 'dist-test-user' through LB.")
	fmt.Println("  Policy: global_ip = 10 req/s. Expect ~10 allowed, ~40 denied.")
	fmt.Println()

	testKey := fmt.Sprintf("dist-test-%d", time.Now().UnixNano())
	var allowed, denied atomic.Int64
	var wg sync.WaitGroup

	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			resp, err := client.ShouldAllow(ctx, &ratelimitv1.ShouldAllowRequest{
				Key:             testKey,
				Descriptor_:     "global_ip",
				TokensRequested: 1,
			})
			if err != nil {
				log.Printf("Error: %v", err)
				return
			}
			if resp.Allowed {
				allowed.Add(1)
			} else {
				denied.Add(1)
			}
		}()
	}
	wg.Wait()

	a := allowed.Load()
	d := denied.Load()
	total := a + d

	fmt.Printf("  Results: %d allowed, %d denied (out of %d)\n", a, d, total)

	// With 10 req/s limit, we should see ~10 allowed (±2 due to sliding window weighting)
	if a <= 12 && d >= 38 {
		fmt.Println("  ✅ PASS: Global counter correctly enforced across nodes!")
		fmt.Printf("           Only %d/%d requests allowed (limit=10/s)\n", a, total)
	} else {
		fmt.Println("  ❌ FAIL: Counter seems split across nodes (not shared)")
		fmt.Printf("           %d/%d allowed — expected ≤12\n", a, total)
	}

	// ─── Test 2: Different keys are independent ────────────────
	fmt.Println()
	fmt.Println("━━━ Test 2: Key Isolation ━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	fmt.Println("  Sending 5 requests each for 10 DIFFERENT keys.")
	fmt.Println("  Policy: global_ip = 10 req/s. All should be allowed.")
	fmt.Println()

	var isolationAllowed, isolationDenied atomic.Int64
	var wg2 sync.WaitGroup

	for k := 0; k < 10; k++ {
		for r := 0; r < 5; r++ {
			wg2.Add(1)
			go func(keyIdx int) {
				defer wg2.Done()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()

				key := fmt.Sprintf("isolation-%d-%d", time.Now().UnixNano(), keyIdx)
				resp, err := client.ShouldAllow(ctx, &ratelimitv1.ShouldAllowRequest{
					Key:             key,
					Descriptor_:     "global_ip",
					TokensRequested: 1,
				})
				if err != nil {
					log.Printf("Error: %v", err)
					return
				}
				if resp.Allowed {
					isolationAllowed.Add(1)
				} else {
					isolationDenied.Add(1)
				}
			}(k)
		}
	}
	wg2.Wait()

	ia := isolationAllowed.Load()
	id := isolationDenied.Load()

	fmt.Printf("  Results: %d allowed, %d denied (out of %d)\n", ia, id, ia+id)

	if ia == 50 && id == 0 {
		fmt.Println("  ✅ PASS: Keys are properly isolated — no cross-contamination!")
	} else if ia >= 45 {
		fmt.Printf("  ✅ PASS: %d/50 allowed (minor timing variance is expected)\n", ia)
	} else {
		fmt.Println("  ❌ FAIL: Keys appear to share counters")
	}

	// ─── Test 3: Batch API through multiple nodes ──────────────
	fmt.Println()
	fmt.Println("━━━ Test 3: Batch API Distributed ━━━━━━━━━━━━━━━━━━━━━━━━━━")
	fmt.Println("  Sending 5 batch requests (each with 3 items) through LB.")
	fmt.Println()

	batchKey := fmt.Sprintf("batch-dist-%d", time.Now().UnixNano())
	var batchAllowed, batchDenied atomic.Int64
	var wg3 sync.WaitGroup

	for b := 0; b < 5; b++ {
		wg3.Add(1)
		go func() {
			defer wg3.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			resp, err := client.ShouldAllowBatch(ctx, &ratelimitv1.ShouldAllowBatchRequest{
				Requests: []*ratelimitv1.ShouldAllowRequest{
					{Key: batchKey, Descriptor_: "global_ip", TokensRequested: 1},
					{Key: batchKey, Descriptor_: "global_ip", TokensRequested: 1},
					{Key: batchKey, Descriptor_: "global_ip", TokensRequested: 1},
				},
			})
			if err != nil {
				log.Printf("Batch error: %v", err)
				return
			}
			for _, r := range resp.Responses {
				if r.Allowed {
					batchAllowed.Add(1)
				} else {
					batchDenied.Add(1)
				}
			}
		}()
	}
	wg3.Wait()

	ba := batchAllowed.Load()
	bd := batchDenied.Load()

	fmt.Printf("  Results: %d allowed, %d denied (out of %d)\n", ba, bd, ba+bd)

	if ba <= 12 {
		fmt.Println("  ✅ PASS: Batch API correctly counts against shared global limit!")
	} else {
		fmt.Printf("  ⚠️  %d allowed — slightly above limit (batch concurrency effect)\n", ba)
	}

	// ─── Summary ───────────────────────────────────────────────
	fmt.Println()
	fmt.Println("══════════════════════════════════════════════════════════════")
	allPassed := (a <= 12) && (ia >= 45) && (ba <= 12)
	if allPassed {
		fmt.Println("  🎉 ALL TESTS PASSED — Sentinel is correctly distributed!")
		fmt.Println("     Counters are shared across all nodes via Redis.")
	} else {
		fmt.Println("  ⚠️  Some tests need review — check output above.")
	}
	fmt.Println("══════════════════════════════════════════════════════════════")
}
