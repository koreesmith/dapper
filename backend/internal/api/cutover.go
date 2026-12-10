package api

import "strings"

// importChecklist is what to do, in order, to move the machines and applications that used the old server over to
// this one after an import. It is the migration's checklist, with the exact address added and the rollback line
// (an import changes nothing on the old server, so there is nothing to roll back) replaced.
func importChecklist(host, ldapsPort, suffix string, r *importResult, managerKept bool, sourceURL string) []string {
	out := []string{}
	for _, l := range cutoverChecklist(host, suffix, &r.migResult, managerKept) {
		switch {
		case strings.HasPrefix(l, "Keep the old server running"):
			out = append(out, "Keep the old server ("+sourceURL+") switched off or read-only for a few days after the switch, in case you need to go back. Nothing was changed on it.")
		case strings.HasPrefix(l, "Stop making changes on the old server"):
			out = append(out, "Run the copy again just before the switch, then stop making changes on the old server: the copy updates what changed and can be repeated as often as you like.")
		case strings.HasPrefix(l, "Password expiry clocks"):
			// an import copies the entries as they are, including when each password was set
		default:
			out = append(out, l)
		}
	}
	if host == "" {
		host = "<this server's address>"
	}
	return append([]string{"Machines should use ldaps://" + host + ":" + ldapsPort + " (or ldap://" + host + " with StartTLS) with the base name " + suffix + ". Every name, group and Linux account setting stays valid, because the directory name is unchanged."}, out...)
}

// serverHost is the name machines use to reach this server's directory: the one saved in the settings, or the name in
// its certificate.
func (s *Server) serverHost() string {
	cfg := s.c()
	if cfg.LDAP.PublicHost != "" {
		return cfg.LDAP.PublicHost
	}
	return nameFromCertificate(cfg.LDAP.CAFile)
}
