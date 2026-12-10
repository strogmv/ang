// Package flowexpr is what every check of the Go expressions a flow step
// holds agrees on: which names an expression reads from the flow's scope
// (Roots, KnownRoot) and which expressions a step may hold at all (Safe).
//
// The normalizer's scope check, flowsem and the typed checker in
// compiler/flowir each had their own copy of both, and they disagreed: item
// 50 of docs/tech-debt-backlog.md had to fix three root walkers with three
// lists of known names, and a call allowed in a condition was refused in a
// mapping.Assign value or a call argument (items 55 and 56).
//
// The standard library's exports come from compiler/rawgo, a leaf package
// that imports nothing of ANG.
package flowexpr
