package v221

import "github.com/shiv3/gocpi/core"

// CommandResponseURL builds the response_url to send with a command: the
// sender's Commands endpoint URL (commandsBase, e.g. baseURL+"/commands")
// followed by the command and a caller-chosen identifier. When the receiver
// POSTs the CommandResult there, the sender's CommandsSenderHandler reads
// "<command>/<id>" with core.CallbackTail(ctx) and can match the result to the
// command it issued.
func CommandResponseURL(commandsBase string, command CommandType, id string) string {
	return core.CallbackURL(commandsBase, string(command), id)
}

// ChargingProfileResponseURL builds the response_url to send with a
// ChargingProfiles request: the sender's ChargingProfiles endpoint URL
// (chargingprofilesBase, e.g. baseURL+"/chargingprofiles") plus "/response"
// and a caller-chosen identifier, which the handler reads with
// core.CallbackTail(ctx).
func ChargingProfileResponseURL(chargingprofilesBase, id string) string {
	return core.CallbackURL(chargingprofilesBase, "response", id)
}
