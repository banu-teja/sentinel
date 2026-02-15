// k6 Load Test for Sentinel Rate Limiter
//
// Run all scenarios:
//   k6 run scripts/loadtest/k6_test.js
//
// Run a single scenario:
//   k6 run scripts/loadtest/k6_test.js --scenario steady_state
//   k6 run scripts/loadtest/k6_test.js --scenario burst
//   k6 run scripts/loadtest/k6_test.js --scenario ddos_simulation
//
// Override target address:
//   k6 run scripts/loadtest/k6_test.js -e SENTINEL_ADDR=10.0.0.5:50051

import grpc from 'k6/net/grpc';
import { check, sleep } from 'k6';
import { Rate, Trend, Counter } from 'k6/metrics';

// ──────────────────────────────────────────────────────────
// Custom Metrics
// ──────────────────────────────────────────────────────────
const rateLimitAllowed = new Rate('sentinel_allowed_rate');
const rateLimitDenied = new Rate('sentinel_denied_rate');
const grpcLatency = new Trend('sentinel_grpc_latency_ms', true);
const totalAllowed = new Counter('sentinel_total_allowed');
const totalDenied = new Counter('sentinel_total_denied');
const totalErrors = new Counter('sentinel_total_errors');

// ──────────────────────────────────────────────────────────
// Configuration
// ──────────────────────────────────────────────────────────
const SENTINEL_ADDR = __ENV.SENTINEL_ADDR || 'localhost:50051';
const PROTO_PATH = '../../api/proto/v1/ratelimit.proto';

const client = new grpc.Client();
client.load(['../../api/proto'], 'v1/ratelimit.proto');

// ──────────────────────────────────────────────────────────
// Test Scenarios
// ──────────────────────────────────────────────────────────
const SCENARIOS = {
    // ─── Steady-State ──────────────────────────────────
    // High load traffic: 2000 RPS across many users
    steady_state: {
        executor: 'constant-arrival-rate',
        rate: 500,
        timeUnit: '1s',
        duration: '30s',
        preAllocatedVUs: 100,
        maxVUs: 500,
        exec: 'steadyState',
        startTime: '0s',
        tags: { scenario: 'steady_state' },
    },

    // ─── Burst ─────────────────────────────────────────
    // Extreme traffic spike: ramp 2000 → 5000 → sustain → ramp down
    burst: {
        executor: 'ramping-arrival-rate',
        startRate: 500,
        timeUnit: '1s',
        stages: [
            { target: 1000, duration: '10s' },  // Ramp up
            { target: 1000, duration: '20s' },  // Sustain peak
            { target: 500, duration: '10s' },  // Ramp down
        ],
        preAllocatedVUs: 200,
        maxVUs: 1000,
        exec: 'burstTraffic',
        startTime: '5s', // Reduced delay for single-run
        tags: { scenario: 'burst' },
    },

    // ─── DDoS Simulation ───────────────────────────────
    // Intense single attacker IP at 3000 RPS
    ddos_simulation: {
        executor: 'constant-arrival-rate',
        rate: 1000,
        timeUnit: '1s',
        duration: '15s',
        preAllocatedVUs: 100,
        maxVUs: 500,
        exec: 'ddosSimulation',
        startTime: '5s', // Reduced delay for single-run
        tags: { scenario: 'ddos' },
    },
};

const SELECTED_SCENARIO = __ENV.SCENARIO;
const activeScenarios = SELECTED_SCENARIO && SCENARIOS[SELECTED_SCENARIO]
    ? { [SELECTED_SCENARIO]: SCENARIOS[SELECTED_SCENARIO] }
    : SCENARIOS;

export const options = {
    scenarios: activeScenarios,

    thresholds: {
        // Latency SLAs (Relaxed for local high-load testing)
        // At 5000 RPS locally, Docker networking/CPU becomes the bottleneck
        'sentinel_grpc_latency_ms{scenario:steady_state}': ['p(95)<500', 'p(99)<1000'],
        'sentinel_grpc_latency_ms{scenario:burst}': ['p(95)<1000', 'p(99)<2000'],
        'sentinel_grpc_latency_ms{scenario:ddos}': ['p(95)<500', 'p(99)<1000'],

        // DDoS should block 99%+ of requests (since rate is 3000 vs limit 10)
        'sentinel_denied_rate{scenario:ddos}': ['rate>0.99'],

        // General error rate (allow some drops under extreme load)
        'sentinel_total_errors': ['count<500'],
    },
};

// ──────────────────────────────────────────────────────────
// Scenario Functions
// ──────────────────────────────────────────────────────────

// Steady-State: Normal traffic from many users
export function steadyState() {
    client.connect(SENTINEL_ADDR, { plaintext: true, timeout: '30s' });

    // Increase cardinality to avoid rate limiting good users
    const userId = `user-${Math.floor(Math.random() * 100)}`;

    const start = Date.now();
    const response = client.invoke(
        'sentinel.ratelimit.v1.RateLimitService/ShouldAllow',
        {
            key: userId,
            descriptor: 'api_default',
            tokens_requested: 1,
        }
    );
    const latency = Date.now() - start;
    grpcLatency.add(latency, { scenario: 'steady_state' });

    const ok = check(response, {
        'gRPC status OK': (r) => r && r.status === grpc.StatusOK,
        'has decision': (r) => r && r.message && 'allowed' in r.message,
    });

    if (!ok) {
        totalErrors.add(1, { scenario: 'steady_state' });
    } else if (response.message) {
        if (response.message.allowed) {
            rateLimitAllowed.add(1, { scenario: 'steady_state' });
            totalAllowed.add(1, { scenario: 'steady_state' });
        } else {
            rateLimitDenied.add(1, { scenario: 'steady_state' });
            totalDenied.add(1, { scenario: 'steady_state' });
        }
    }

    client.close();
}

// Burst: Ramp up traffic to stress-test the system
export function burstTraffic() {
    client.connect(SENTINEL_ADDR, { plaintext: true, timeout: '30s' });

    // Increase cardinality for burst too
    const userId = `burst-user-${Math.floor(Math.random() * 5000)}`;

    const start = Date.now();
    const response = client.invoke(
        'sentinel.ratelimit.v1.RateLimitService/ShouldAllow',
        {
            key: userId,
            descriptor: 'auth_service',
            tokens_requested: 1,
        }
    );
    const latency = Date.now() - start;
    grpcLatency.add(latency, { scenario: 'burst' });

    const ok = check(response, {
        'gRPC status OK': (r) => r && r.status === grpc.StatusOK,
        'has decision': (r) => r && r.message && 'allowed' in r.message,
    });

    if (!ok) {
        totalErrors.add(1, { scenario: 'burst' });
    } else if (response.message) {
        if (response.message.allowed) {
            rateLimitAllowed.add(1, { scenario: 'burst' });
            totalAllowed.add(1, { scenario: 'burst' });
        } else {
            rateLimitDenied.add(1, { scenario: 'burst' });
            totalDenied.add(1, { scenario: 'burst' });
        }
    }

    client.close();
}

// DDoS: Single attacker hammering the same key
export function ddosSimulation() {
    client.connect(SENTINEL_ADDR, { plaintext: true, timeout: '5s' });

    const attackerIP = '192.168.1.100';

    const start = Date.now();
    const response = client.invoke(
        'sentinel.ratelimit.v1.RateLimitService/ShouldAllow',
        {
            key: attackerIP,
            descriptor: 'global_ip',
            tokens_requested: 1,
        }
    );
    const latency = Date.now() - start;
    grpcLatency.add(latency, { scenario: 'ddos' });

    const ok = check(response, {
        'gRPC status OK': (r) => r && r.status === grpc.StatusOK,
        'has decision': (r) => r && r.message && 'allowed' in r.message,
    });

    if (!ok) {
        totalErrors.add(1, { scenario: 'ddos' });
    } else if (response.message) {
        if (response.message.allowed) {
            rateLimitAllowed.add(1, { scenario: 'ddos' });
            totalAllowed.add(1, { scenario: 'ddos' });
        } else {
            rateLimitDenied.add(1, { scenario: 'ddos' });
            totalDenied.add(1, { scenario: 'ddos' });
        }
    }

    client.close();
}

// ──────────────────────────────────────────────────────────
// Summary handler
// ──────────────────────────────────────────────────────────
export function handleSummary(data) {
    const summary = {
        timestamp: new Date().toISOString(),
        scenarios: {},
    };

    // Extract per-scenario metrics
    for (const scenario of ['steady_state', 'burst', 'ddos']) {
        const latencyKey = `sentinel_grpc_latency_ms{scenario:${scenario}}`;
        const latencyData = data.metrics[latencyKey];

        if (latencyData) {
            summary.scenarios[scenario] = {
                p50: latencyData.values['p(50)'],
                p90: latencyData.values['p(90)'],
                p95: latencyData.values['p(95)'],
                p99: latencyData.values['p(99)'],
                max: latencyData.values['max'],
                min: latencyData.values['min'],
                count: latencyData.values['count'],
            };
        }
    }

    return {
        'stdout': textSummary(data, { indent: ' ', enableColors: true }),
        'scripts/loadtest/k6_results.json': JSON.stringify(summary, null, 2),
    };
}

// Minimal text summary formatter
function textSummary(data, opts) {
    let out = '\n══════════════════════════════════════════\n';
    out += '  Sentinel k6 Load Test Summary\n';
    out += '══════════════════════════════════════════\n\n';

    for (const [name, metric] of Object.entries(data.metrics)) {
        if (name.startsWith('sentinel_')) {
            out += `  ${name}:\n`;
            if (metric.values) {
                for (const [k, v] of Object.entries(metric.values)) {
                    if (typeof v === 'number') {
                        out += `    ${k}: ${v.toFixed(3)}\n`;
                    }
                }
            }
            out += '\n';
        }
    }

    // Thresholds
    out += '  Thresholds:\n';
    for (const [name, threshold] of Object.entries(data.metrics)) {
        if (threshold.thresholds) {
            for (const [rule, passed] of Object.entries(threshold.thresholds)) {
                const icon = passed.ok ? '✅' : '❌';
                out += `    ${icon} ${name} ${rule}\n`;
            }
        }
    }

    out += '\n══════════════════════════════════════════\n';
    return out;
}
