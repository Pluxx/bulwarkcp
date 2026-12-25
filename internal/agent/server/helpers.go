package server

// Helpers are subcommands of the agent binary. The agent starts itself with one of them to do work as another user
// or outside its sandbox. Each area registers its own in an init function.
var Helpers = map[string]func(args []string) error{}
