// Package execport is a TEMPORARY copy of the execution-side pure functions the facts job and the backtest call
// (investment_assistant/execution: plan_levels, targets, basis, positions, plan_line, account, retrospect).
//
// Those functions belong to phase 1+2 (domain/{plan,account,basis,targets,retrospect}), which is ported in a separate
// run. At merge time the orchestrator replaces this package with those, after checking with this package's tests and
// the shadow run that both give the same results. Registered in backend/OWNERSHIP.md under 「临时副本」.
package execport
