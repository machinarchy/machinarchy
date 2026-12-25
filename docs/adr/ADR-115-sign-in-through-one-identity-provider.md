# ADR-115: People can sign in through one outside identity provider, and local sign-in stays

**Status:** Accepted 2026-12-23 (owner).
**Date:** 2026-12-23
**Decides:** single sign-on, from the stage I backlog of `docs/product/product-vision.md` ("Identity and tenancy")
**Amends:** ADR-0002 (decision 7: "do not add a new identity provider or dependency" no longer holds for people signing in; workspaces, roles and API tokens stand)
**Builds on:** ADR 0002, ADR 0003, ADR-099, ADR-111

## Context

- People sign in with a username or email and a bcrypt password (`internal/service/auth_service.go`). There is no single sign-on and no second factor. `docs/operator/deploy.md` advises a proxy with the company login in front.
- After the password check nothing depends on the password: `startSession` records a session, and each request checks that session and reads the current role (`internal/transport/http/middleware/auth.go`). Another proof of identity can end in the same call.
- An account without a usable password already exists: `domain.LockedPasswordHash`. Today it means only "added by an owner, not activated yet". `ReissueMemberLink` and `activateAddedMember` (`internal/store/accounts/member_add.go`) hand such an account to whoever holds a new activation token.
- A sign-in to a locked account is refused without the bcrypt work, because the stored value is not a hash. An unknown name does cost that work, so the time of the answer can tell the two apart. Few accounts are locked today; with single sign-on many would be. *(Fixed in 145.18: every refused password now costs the same work, a locked account too.)*
- `MACHINARCHY_PUBLIC_URL` is read only when mail is configured (`internal/platform/bootconfig/mail.go`).
- An invitation is accepted in the CLI by choosing a password. The web UI has no page for it.
- The CLI signs in with a password or an API token.

## Decision

### 1. The provider says who somebody is, Machinarchy says what they may do

- Roles, environment roles and membership stay in Machinarchy. Groups and roles sent by the provider are ignored.
- A provider account alone gives no access. Somebody nobody invited is refused and no account is created, also when open signup is on.
- After the provider's answer is checked, the existing session is created. Sessions, cookies, logout and API tokens do not change.

### 2. OpenID Connect first, GitHub second, no LDAP and no SAML

- One OpenID Connect connector serves Google, Microsoft Entra ID, Okta, Keycloak and any other provider that follows the standard. The names are presets: help text, a logo and the form of the issuer address.
- GitHub's sign-in for people is OAuth without an ID token, so it is a second, small connector, built after the first one works.
- One provider is active at a time.
- Token checks and discovery come from a maintained library, not from our own code.

### 3. Set at deployment, shown in the web UI

- Settings: `MACHINARCHY_SSO_PROVIDER` (`google`, `microsoft`, `okta`, `keycloak`, `oidc`, later `github`), `MACHINARCHY_SSO_ISSUER`, `MACHINARCHY_SSO_CLIENT_ID`, `MACHINARCHY_SSO_CLIENT_SECRET_FILE`, `MACHINARCHY_SSO_NAME` (text of the button). Empty means off, and then nothing changes.
- `MACHINARCHY_PUBLIC_URL` is required with a provider and is read without mail too. In production it must be `https`. The redirect address is built from it, never from the request.
- An owner sees the providers as cards under Settings: which one is on, whether it answers, the redirect address to copy, and the settings to write. The page changes nothing and never shows the secret. A stolen owner session therefore cannot point sign-in at another provider.
- A wrong setting stops the start and names the variable. A provider that does not answer does not stop it: local sign-in works, the card says so, and the server tries again.

### 4. The sign-in

- Authorization code flow with PKCE, `state` and `nonce`. An attempt lives 10 minutes, works once, and is bound to the browser that began it. It is stored in the database, so any replica can finish it.
- The ID token's signature, issuer, audience, expiry and nonce are checked. The issuer must match exactly, so Microsoft's shared "common" address is refused: the address of one tenant is needed.
- The provider's tokens are not stored. Only the scopes `openid`, `email` and `profile` are asked for.
- After sign-in the browser goes only to a path of this server.
- The routes are covered by the limits per client network. A refusal tells the person to ask an owner, and does not say whether an account exists.

### 5. An account is found by the provider's permanent ID

- A new table connects a user to `(issuer, subject)`, unique. Email is never used to find or join accounts: it can change, be reused, or be unverified.
- There are two ways to connect:
  - **Accepting an invitation or activation link:** the person chooses "Continue with NAME" instead of a password. The one-time token is the proof, as it is today. This needs a web page for accepting; the token is in the part of the address after `#`, which is not sent to the server or written to its logs.
  - **An existing local user:** connects while signed in, after typing the current password again. They keep the same user, role and history. Without the password a stolen session could add its own way back in.
- Connecting and disconnecting are audited. Disconnecting is refused when the account has no password.
- Removing a member deletes the connection in the same transaction.
- "Not activated yet" becomes a state of its own and is no longer read from the locked password. An activation link is refused for an account with a connection.

### 6. Local sign-in stays

- `MACHINARCHY_LOCAL_LOGIN` is `everyone` (default) or `owners`. An upgrade changes nothing by itself.
- With `owners`, only an owner may sign in with a password. The refusal comes after the password check, so it tells nothing to someone who does not know the password. `owners` without a provider stops the start.
- At least one owner always keeps a usable password. The store enforces it together with the rule about the last owner (ADR 0003, decision 4), for a role change, a removal and a disconnect.
- A locked account costs the same time at sign-in as an unknown one.

### 7. The CLI

- `machinarchy login` offers "sign in with the browser" when the server has a provider. It opens the browser, receives a one-time code on `127.0.0.1` and exchanges it, with its own PKCE proof, for a session. The code lives 60 seconds and works once.
- The browser page asks before it lets the CLI in, and names the account.
- On a computer without a browser an API token is used, as today.

## Consequences

- A company can use its own accounts and its own second factor. Machinarchy stores fewer passwords.
- **Somebody blocked at the provider is not signed out here.** A session lasts until it ends (24 hours by default), and API tokens until they expire (up to 365 days). With `everyone`, a local password works too. An owner has to remove the member. The operator guide must say this first.
- Logout ends the Machinarchy session, not the one at the provider.
- The second factor of phase 104 would be asked at a local sign-in only. How somebody without a local password confirms a dangerous action is left to that ADR.
- Some providers give a different subject to each registered application (Microsoft does). A new client ID or issuer then means that everybody connects again, through an owner with a password.
- The server makes requests to the provider, so an egress firewall needs a rule for it.
- New: a dependency, a table for connections and one for attempts on both databases, and two settings groups.
- A server whose only owner has forgotten the password is not helped by this.

## Alternatives considered

- **LDAP and Active Directory directly:** Machinarchy would handle the company's passwords. A provider such as Keycloak can stand in front of a directory.
- **SAML:** signed XML is hard to check safely, and many products that speak SAML also speak OpenID Connect.
- **All the providers Rancher has:** many connectors to test and keep safe, for the same result.
- **Setting the provider in the web UI, as Rancher does:** easier, but a stolen owner session could then take over the sign-in of everybody. ADR-099 keeps a similar setting at deployment for the same reason.
- **Creating an account at the first sign-in:** with a public provider such as Google, anybody could get one.
- **Joining accounts by email:** whoever gets an old address gets the account.
- **Removing local passwords:** a provider that is down would lock out everybody.
- **Only the proxy of `docs/operator/deploy.md`:** it protects the page, but Machinarchy still does not know who came through, and a second password is needed.

## Owner decisions

- 2026-12-23: `everyone` is the default of `MACHINARCHY_LOCAL_LOGIN` for new servers too.
- 2026-12-23: a session that came from a provider lasts as long as any other (24 hours by default).
