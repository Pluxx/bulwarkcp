//go:build race

package redact

func init() { slower = 5 } // the race detector slows this code down about tenfold
