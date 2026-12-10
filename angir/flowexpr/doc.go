// Package flowexpr is what every check of the Go expressions a flow step
// holds agrees on: which expressions a step may hold at all (Safe).
//
// A condition, a mapping.Assign value and a call argument each had their own
// rule: a call allowed in a logic.Check condition since item 50 of
// docs/tech-debt-backlog.md was refused in a mapping.Assign value or a call
// argument, and a composite literal in a mapping.Assign was accepted with
// anything inside it (item 56).
package flowexpr
