package launch

import (
	"os"
	"runtime"
)

var hostOS = runtime.GOOS

// lookup reads the environment of this program; tests replace it.
var lookup = os.LookupEnv
