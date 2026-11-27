# Bug-hunt rounds

The loop runs up to 5 rounds of hunting and fixing, started 2026-11-28 on main b3f7614 (after CR-0305).

**Stop rule:** after round 3, stop at the first round that has no critical findings and whose real findings (critical + high + medium) fell by less than 15% from the round before. Never run more than 5 rounds.

**Load targets:** pages p95 < 500 ms and p50 < 200 ms; writes p95 < 300 ms; bulk p95 < 1 s; errors < 1%. Measured with 150k seeded requests at 10, 25 and 40 users (`scripts/loadtest.sh`).

**Hunt areas:** each round has nine hunters, one per area:
- access and scope
- input handling
- data integrity
- integrations
- background jobs
- user screens
- admin screens
- code quality
- load

## Baseline (before round 1, branch tools/loadtest)

| Users | Pages p50 / p95 | Writes p95 | Bulk p95 | Errors |
|---:|---|---:|---:|---:|
| 10 | 45 / 519 ms | 61 ms | 3,691 ms | 0% |
| 25 | 1,119 / 2,168 ms | 365 ms | 31,559 ms | 0% |
| 40 | 1,827 / 3,528 ms | 1,596 ms | 53,969 ms | 0% |

## Round 1

Status: hunting (nine hunters started).
