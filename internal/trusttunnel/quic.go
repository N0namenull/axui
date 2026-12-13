package trusttunnel

// quicAllowed reports whether this build includes QUIC. The micro registry
// never registers QUIC transports, so HTTP/3 fails closed.
func quicAllowed() bool { return false }
