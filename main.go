package main

import (
	"os"

	"github.com/ernilambar/komit/internal/app"
)

// version is the build version, overridable at release time via
// -ldflags "-X main.version=vX.Y.Z".
var version = "dev"

func main() {
	os.Exit(app.Run(version))
}
