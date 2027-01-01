package cli

// Version 与 BuildDate 在构建时通过 -ldflags "-X ..." 注入。
var (
	Version   = "dev"
	BuildDate = "unknown"
)
