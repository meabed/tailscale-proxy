//go:build linux

package core

func platformService() (serviceSystem, bool) {
	return serviceSystem{
		kind:     "systemd",
		unitPath: "/etc/systemd/system/dev-code-proxy.service",
		binPath:  "/usr/local/lib/dev-code-proxy/dcp",
	}, true
}
