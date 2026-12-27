package render

import _ "embed"

//go:embed templates/go.Dockerfile
var goDockerfile string

// GoDockerfile builds the program of a Go module. It has no variables: what differs between apps comes as a build argument.
func GoDockerfile() string { return goDockerfile }
