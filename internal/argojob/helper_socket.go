package argojob

func (r holdRuntime) socketName(uid string) string {
	if r.socket != "" {
		return r.socket
	}
	return "@oberth-hold-" + uid
}
