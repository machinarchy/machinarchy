# CLI messages

<!-- Generated from internal/cli/msg by `go test ./internal/cli/msg -run TestMessagesDoc -update`. Do not edit. -->

Every error and warning the CLI prints, with the reason and the next step. `{name}` is replaced by a value when the message is shown.

## Errors

### `auth.logout_unconfirmed`

Signed out locally, but the server could not be told: {why}.

*Why:* The session may still be active on the server.

*Next:*

```text
machinarchy login
machinarchy logout
```

### `confirm.required`

This needs confirmation, and --yes is not enough here ({what}).

*Next:*

```text
{next}
```

### `input.required`

{flag} is required when nothing can be asked.

*Why:* {why}

*Next:*

```text
{next}
```

## Warnings

### `auth.device_token_failed`

Could not create a device token, so you stay signed in for this session only.

*Why:* {why}

*Next:*

```text
machinarchy login
```

### `auth.logged_out_token`

The saved token was removed from this computer. It still works until it expires or is revoked.

*Next:*

```text
{next}
```

### `auth.password_tokens_unknown`

The server did not say what happened to your API tokens, so they may all still work.

*Why:* It is older than this CLI and cannot end them with a password change.

*Next:*

```text
machinarchy login {server}
machinarchy tokens revoke NAME
```

### `auth.pin_ends`

With --ca-file the authority saved for {server} is no longer the only one that counts.

*Why:* Everything this computer trusts counts too, such as a company proxy that opens the encryption.

*Next:*

```text
To trust only the server's own authority, stop here and use --ca-fingerprint.
```

### `auth.pin_unused`

With --ca-file the authority saved for {server} at this address does not count for this sign-in, nor for the server it saves.

*Why:* Everything this computer trusts counts too, such as a company proxy that opens the encryption.

*Next:*

```text
To trust only the saved authority, stop here and sign in without --ca-file.
```

### `auth.previous_sign_in_failures`

{tries} failed since your last sign-in, with a wrong password or code.

*Why:* That was on {when} with {with}. If it was not you, change your password.

*Next:*

```text
machinarchy password
```

### `auth.second_factor_setup`

This server requires a second factor of its owners. Until you set one up, this session can do nothing else.

*Why:* A stolen password is then not enough to control every host.

*Next:*

```text
Open {server} in a browser, sign in and follow the setup. Then: machinarchy login
```

### `config.execution_off`

Execution is off on this server, so nothing runs yet.

*Next:*

```text
machinarchy runtime-config get
```

### `host.added_no_connect`

{host} added, but the server cannot connect to it{reason}.

*Why:* Check that {endpoint} is reachable from the server and that the login works.

*Next:*

```text
machinarchy hosts show {host}
```

### `host.added_waiting_key`

{host} added. It is waiting for key approval: nothing was trusted.

*Why:* Trust the key only after you compared it with the one on the machine.

*Next:*

```text
{next}
```

### `run.cancel_unreached`

{hosts} could not be reached while cancelling; the command may still be running there.

### `run.drift`

{deviant} hosts printed something different from the other {majority}.

### `run.lost_contact`

Lost contact with the server; the run keeps going.

*Next:*

```text
machinarchy run {id} --follow
```

### `run.partial`

{ok} of {total} hosts succeeded, {failed} did not

*Next:*

```text
machinarchy run {id} --retry-failed
```

### `run.submit_interrupted`

Interrupted while sending the run. It may or may not have been created.

*Next:*

```text
machinarchy run   (see whether it is there)
the same command with --idempotency-key {key}   (send it again; it runs once)
```

### `run.submit_lost`

The connection ended while sending the run. It may or may not have been created.

*Why:* {why}

*Next:*

```text
machinarchy run   (see whether it is there)
the same command with --idempotency-key {key}   (send it again; it runs once)
```

### `run.unknown`

A command on a "timed out" or "outcome unknown" host may still have run.

### `workflow.start_interrupted`

Interrupted while starting the workflow. The run may or may not have been created.

*Next:*

```text
machinarchy workflows runs {name}   (see whether it is there)
the same command with --version {version} --idempotency-key {key}   (start it again; it runs once, but a server up to 0.52 starts a second run)
```

### `workflow.start_lost`

The connection ended while starting the workflow. The run may or may not have been created.

*Why:* {why}

*Next:*

```text
machinarchy workflows runs {name}   (see whether it is there)
the same command with --version {version} --idempotency-key {key}   (start it again; it runs once, but a server up to 0.52 starts a second run)
```
