package caddy

// siteRoutes returns the server's routes without the leading ones that settle the visitor address, so a test can refer
// to host routes by position.
func siteRoutes(server *Server) []*Route {
	return server.Routes[len(clientAddressRoutes(server.TrustedProxies.Ranges)):]
}
