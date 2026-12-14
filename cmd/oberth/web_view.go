package main

import "encoding/json"

// webBearerCommand is the Browser access guide's command for a sign-in bearer:
// an unused identity name, the given upstream scope, one hour, a new private
// file inside a new private directory.
func webBearerCommand(scope string) string {
	return "mkdir -m 700 <private-directory>\noberth uplink add --identity <unused-name> --scope " + shellArgument(scope) + " --ttl 1h --bearer-file <private-directory>/browser.token"
}

// installWebView tells the administrator how to open the web view: the browser
// trusts the installation's CA, printed above as Server CA, and signs in with a
// bearer the commands below create.
func installWebView() string {
	return "Web view:\n1. Trust the Server CA shown above in your browser.\n2. Create a sign-in bearer with these commands:\n" + webBearerCommand(`["<upstream>"]`) + "\n3. Open the server URL and sign in with the bearer from the new file."
}

// joinedWebView names the joined profile's CA file; an administrator writes the
// bearer for the joined identity's own scope.
func joinedWebView(ca string, scope []string) string {
	raw, _ := json.Marshal(append([]string{}, scope...))
	return "Web view: trust " + ca + " and sign in with a bearer an administrator writes with:\n" + webBearerCommand(string(raw))
}
