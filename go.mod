module wayfinder

go 1.27.0

toolchain go1.27.3

require (
	github.com/coder/websocket v1.8.14
	github.com/google/go-cmp v0.7.0
	github.com/miekg/dns v1.1.72
	github.com/sagernet/sing v0.9.4
	github.com/sagernet/sing-box v1.14.1
	go.yaml.in/yaml/v3 v3.0.5
	golang.org/x/crypto v0.54.0
	golang.org/x/net v0.57.0
	golang.org/x/sync v0.22.0
	golang.org/x/sys v0.47.0
	golang.org/x/time v0.15.0
)

require (
	go4.org/netipx v0.0.0-20231129151722-fdeea329fbba // indirect
	golang.org/x/mod v0.37.0 // indirect
	golang.org/x/text v0.40.0 // indirect
	golang.org/x/tools v0.47.0 // indirect
)

ignore ./web/node_modules
