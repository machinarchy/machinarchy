package resource

// Commands and steps that several entries share. {host} and {run} are replaced
// by the names of the answer.
const (
	checkHost   = "machinarchy hosts check {host}"
	showHost    = "machinarchy hosts show {host}"
	showOutput  = "machinarchy run {run} --host {host}"
	retryFailed = "machinarchy run {run} --retry-failed"

	lookFirst = "Look at the host before you run it again."
)

// errorExplanations has an entry for every error class. Ran is RanUnknown
// wherever the task may have run: when in doubt, that is the answer.
var errorExplanations = map[ErrorClass]Explanation{
	ErrorClassConnectionRefused: {Summary: "The host refused the connection.", Ran: RanNo,
		Why: "Nothing accepts SSH at that address and port.", Next: "Check that SSH is running there and the port is right, then test it.", Command: checkHost},
	ErrorClassConnectionTimedOut: {Summary: "The host did not answer in time.", Ran: RanNo,
		Why: "The host is off, the address is wrong, or a firewall drops the connection.", Next: "Check the address and the firewall, then test it.", Command: checkHost},
	ErrorClassConnectionFailed: {Summary: "The server could not connect to the host.", Ran: RanNo,
		Why: "The name is not known in DNS, or the network broke before the sign-in.", Next: "Test the connection to see which it is.", Command: checkHost},
	ErrorClassAuthenticationFailed: {Summary: "The host refused the sign-in.", Ran: RanNo,
		Why: "The user name is wrong, or the host does not accept this key or password.", Next: "Check the user, and that the key is installed for it, then test it.", Command: checkHost},
	ErrorClassHostKeyRejected: {Summary: "The host's SSH key is not the one you trust.", Ran: RanNo,
		Why: "The host was reinstalled, or another machine answers at its address.", Next: "Ask whoever runs the host about the new key before you trust it.", Command: showHost},
	ErrorClassTargetNotAllowed: {Summary: "This server's network rules do not allow that address or port.", Ran: RanNo,
		Why: "Whoever runs the server decides where it may connect.", Next: "See which rule refused it, then change the address or the rule.", Command: checkHost},
	ErrorClassTimeout: {Summary: "It took longer than its time limit and was stopped.", Ran: RanUnknown,
		Why: "It may have done all of its work, part of it or nothing.", Next: "Look at the host, then run it again with a longer --timeout if it needs one.", Command: showOutput},
	ErrorClassRemoteExecutionFailed: {Summary: "The connection was lost while the command was starting or running.", Ran: RanUnknown,
		Why: "The host did not say how the command ended.", Next: lookFirst, Command: showOutput},
	ErrorClassExecutorUnavailable: {Summary: "The helper program that starts commands is not available.", Ran: RanNo,
		Why:  "The server has no builds of it (MACHINARCHY_EXECUTOR_DIR is not set), or it cannot use its directory on the host.",
		Next: "Ask whoever runs the server to set MACHINARCHY_EXECUTOR_DIR; if it is set, look at the host's Executor condition.", Command: showHost},
	ErrorClassExecutionDenied: {Summary: "This server does not allow running this.", Ran: RanNo,
		Why: "Running commands is off, or the program is not on the server's list.", Next: "Ask whoever runs the server to allow it, then run it again.", Command: retryFailed},
}
