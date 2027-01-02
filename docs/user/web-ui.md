# Web UI: sign in and run a program

The server serves the web UI at the same address as the API, for example
<http://localhost:8080>. The server image includes it; a server built from
source includes it only after the UI is built (see [Getting
Started](../developer/getting-started.md#build-the-web-ui)).

| I want to | |
|---|---|
| set up a new server | [Sign in](#sign-in) · [Add your first Host](#add-your-first-host) · [Check a host key](#check-a-host-key) · [Invite people](#invite-people) |
| find something | [Pick an environment](#pick-an-environment) · [Find a Host](#find-a-host) · [The page of a Host](#the-page-of-a-host) |
| run a command | [Run a program](#run-a-program) · [Run from a template](#run-from-a-template) · [Follow a run](#follow-a-run) · [Retry failed hosts](#retry-failed-hosts) |
| say yes or no to a change | [Approve or reject](#approve-or-reject) |
| change files, packages and services | [Configurations, assignments and plans](#read-configurations-and-assignments) · [Import a file](#import-a-file) · [Files](#files) |
| know who may do what | [Who may do what](#who-may-do-what) |

The pictures on this page show made-up Hosts. To click through the same UI
without a server, open the [demo](https://machinarchy.github.io/machinarchy/demo/).

In the UI you add Hosts, run programs and follow them, approve waiting changes,
work with configurations, assignments and plans, import a file, and invite people. Workflows,
templates, schedules, groups, policies and the other settings can be read there
and are changed with the [CLI](README.md), which the UI also [gives you](#get-the-cli).

## Sign in

Open the server's address and sign in with your username or email and your
password, the same account the CLI's `login` uses. On a new server that is
`admin` with the password set in `MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD` before
the first start. Your account menu (the round button, top right) says who you
are and your role. In it, **Theme** is **System**, **Light** or **Dark**, and
**Quiet mode** hides the mascot and friendly lines and stops small animations.
Both apply at once and are kept per browser. **Setup guide** opens the first
steps again, **The words used here** says in one sentence each what a host, a run,
a plan or a rollout is, **What's new** and **Report a problem** are explained
below, as is **Your account**, and **Sign out** ends the session.

From your second sign-in on, a line above the page says when you signed in the
time before, with what and from which address. If somebody typed a wrong password
or code for your account since then, it says how many times. That line stays until
you close it; without failed tries it goes with the next page. If the sign-in was
not yours, change your password.

After an update, **What's new** stands once above the page: up to three lines
about what you will notice, and a link to all changes. **Got it** closes it for
good, for you in this browser. A new server has none, and Quiet mode hides it;
your account menu opens it at any time.

**Report a problem** opens the bug form on GitHub, where you need an account, in
a new tab. Only the version of this server is filled in: no host name, no
command, no output and not the server's address. Everybody can read the form, so
leave out names, addresses, passwords and keys; for a security problem the same
window leads to the private form. Until you press **Open the form**, nothing is
sent and GitHub is not asked for anything. The button is also beside a mistake of
the server and on a page that stopped working, which says so and offers **Reload
the page**; what runs on your hosts goes on.

A server in production mode (the default) sets a secure session cookie, so put
it behind HTTPS. See [settings](../operator/settings.md#login-sessions).

**Somebody sent you a link?** Open it, choose a password (and a username, when the
link came by email), and you are in. A link works once. When it says that it does
not work any more, ask the owner who sent it for a new one.

### Get the CLI

**Get the CLI** in your account menu, on the sign-in page and beside the commands
gives you the CLI for your own computer, in the version of this server: macOS,
Linux or Windows. **Download** is a file from GitHub and one command that checks
it and puts it in place; **curl** (**PowerShell** on Windows) is one command that
does all of it. The last step signs in to this server. The address of the server
with `/cli` at the end opens the same window, also before you sign in. A server
that runs no release, such as a development build, links to all releases instead.

### Change your password

Open your account menu and choose **Your account**. **Password** asks for your current
password and, twice, for the new one: 12 to 72 bytes (a letter outside English
or an emoji takes more than one), not a common password, one repeated character
or a run such as `123456789012`, and without your username or the name in your
email address. A wrong current password counts as a failed sign-in, so after
several you have to wait.

The change ends every sign-in of your account, in every browser and in the CLI,
the one you are using too: sign in again with the new password.

- **API tokens keep working**, also the device tokens the CLI got from "stay
  signed in". If someone else may know your password, tick **Also end my API
  tokens**: every script and computer that used one needs a new one, and
  schedules made with one stop. The sign-in page then says how many were ended
  and how many still work.
- **Schedules made while you were signed in with your password keep running.**
  Stop one with `machinarchy schedules disable NAME`.

If you forgot the password, you can't change it here. In the CLI the same is
[`machinarchy password`](commands.md).

### See where you are signed in

**Your account** also lists **Where you're signed in**: with which browser or
the CLI, from which address and since when. The browser's name is what it says
about itself. **Sign out** beside a line ends that sign-in at once; on the line
**This browser** it signs you out here. **Sign out everywhere** ends all of
them. If you don't know one, end it and change your password.

API tokens are not in the list, also those the CLI got from "stay signed in".
In the CLI the same is [`machinarchy sessions`](commands.md).

To put Machinarchy on a phone's home screen, open its address and choose
**Share**, **Add to Home Screen** in Safari, or **Add to Home screen** in
Chrome's menu. The icon opens the normal browser, so the address stays in sight
and sign-in works as before.

The browser tab names the page, with the number of things that need you first,
as the bell counts them: **(2) Hosts · Machinarchy**. A run's page says how the
run ended (**Failed: r-1a2b3c4d**), so you can wait in another tab. No command,
argument or name you typed is in a title, because titles stay in the browser's
history.

### Set up two-factor sign-in

With a second factor, a stolen password alone does not let anybody in: signing in
as an owner also asks for a code from your phone. A new server asks its owner to
set one up at the first sign-in; **Not now** skips it. You find it again in the
account menu under **Two-factor sign-in**.

1. Enter your password and choose **Show the picture to scan**.
2. Scan the picture with an authenticator app, or type the key into it. Any app
   for time-based codes works. The picture is drawn in your browser.
3. Type the 6 digits the app shows and choose **Turn it on**.
4. Keep the 10 recovery codes: copy, save or print them. They are shown only now,
   and each signs you in once. Keep them where you also have them without this
   computer and without the phone.

Everywhere else you are signed out. API tokens work as before.

- **Signing in** asks for the code after the password. A code works once and
  changes every 30 seconds. If a right-looking code is refused, check the clock of
  the phone. After 10 wrong codes in 24 hours only a recovery code works.
- **Lost the phone?** Choose **Use a recovery code** at sign-in. Then open
  **Two-factor sign-in** and choose **New phone or new recovery codes**; it asks
  for the password and another recovery code. The old phone and codes stop.
- **No recovery codes either?** Another owner opens **Settings**, **Members** and
  chooses **Lost their phone** beside your name. The only owner of a server uses
  [a command on the server](../operator/runbook.md#an-owner-lost-their-second-factor).
- **Some changes ask for a code again**, also when you are signed in: making
  somebody an owner, and removing somebody's second factor. A recovery code does
  not work there. [All of them](../operator/settings.md#a-fresh-code-for-dangerous-changes).
- Only owners are asked for a code. An operator can set one up in advance.
- A server can [require it of its owners](../operator/settings.md#login-sessions).
  An owner without one then sees only the setup.

## Add your first Host

<picture>
  <source media="(prefers-color-scheme: light)" srcset="pictures/welcome-light.png">
  <img src="pictures/welcome-dark.png" alt="The first page of a new server: how a change goes in four lines, and below it four steps. The first one, Add your first host, is marked." width="720">
</picture>

A server with no Hosts opens on **Welcome to Machinarchy**. It says in four
lines how a change goes (you ask, you see it first, someone says yes, it runs)
and then leads you through it: add a Host, check its key, run a read-only check
and, for an owner, [invite someone](#invite-people) who can say yes. The step to do next is marked,
and a step is done when the server shows it. **Skip the guide** hides it in this
browser; **Setup guide** in your account menu brings it back. Once the first Host
is added, the Hosts page shows the list; open **Setup guide** for the other steps.

Approving needs a second `owner`. Add them on the server's first day: people set
up in its first 24 hours can approve each other's changes at once, later each new
one waits 7 days ([accounts one person set up](../operator/execution.md#run-approval)).
Nothing waits for a yes until you choose what should.

Only an `owner` can add a Host, as with `machinarchy hosts add`. Press **Add
host** (in the guide or above the Hosts list), then give a name, an address
(port 22 unless you add `:port`), a key and, optionally, labels as `key=value`.
With an environment picked at the top, the Host is added to it. Nothing is
installed or changed on the machine.

<picture>
  <source media="(prefers-color-scheme: light)" srcset="pictures/add-host-light.png">
  <img src="pictures/add-host-dark.png" alt="The window Add a host: a name, an address, the key deploy-key with its user and fingerprint, labels, the same command for the terminal, and the button Add and test connection." width="720">
</picture>

**Key** is how Machinarchy signs in (an access profile). Pick one that is there:
the form says which user it signs in as and, for a key the server made, shows its
fingerprint and the command that puts its public half on the machine. Or press
**New key**; what you typed stays:

- **Machinarchy makes it** (recommended): give the user name Machinarchy signs in
  as and press **Create key**. The server makes an ed25519 key and keeps the
  private half; the page shows only the public key, its fingerprint and one
  command to run on the machine, signed in as that user. Copy the command, run it,
  then press **Continue to add the host**: the new key is picked. Machinarchy does
  not run the command. The CLI does the same with
  `machinarchy access add NAME --how ssh-key --user USER --generate-key`.
- **Use a key you already have**: the page shows the CLI command that adds it from
  a file on your computer, waits, and picks the key when it is there. A private key
  never goes through the browser.

With no Hosts listed, the page also offers **Install an agent**, which adds an
agent Host.

The menu on the left has **Hosts**, **Runs** and **Approvals**, then the groups
**Automation** and **Configuration**. A group opens and closes; the group of your
page is open (**Automation** on a page outside both), and this browser remembers
what you opened. **Settings** is the gear at the top: on its pages the menu lists
only them, with **Back to Hosts**. While a Hosts page is open, the menu says how
many Hosts need you, are unreachable or are being worked on; a state with no Host
has no row. `[` or the button at the foot collapses the menu to icons, and this
browser remembers that; a group's icon then opens its first page, and pointing at
it or focusing it with the keyboard lists the others. The foot also says whether
the server is ready and which release it runs, and opens **Server**.

Above the foot, **Running now** shows the newest run that is running: its kind,
its time and how many of its Hosts are done; it opens the run, and says how many
more run. Outside Settings, when nothing runs and nothing needs you, Rivet says
so. In a low window Rivet gives way to the menu.

On a phone the menu opens from the button at the left of the top bar, and pages
get the full width. It is the same list, without the states under Hosts, and at
its foot are the run in progress, your account (theme, quiet mode, **Setup
guide**, **Sign out**), the gear and the server line. The gear swaps the list for
the pages of Settings; **Back to the menu** swaps it back. The menu closes when
you pick a page, press the cross or tap beside it. The environments open as a
panel under the bar, and the search window fills the screen.

Tables have no columns on a phone: each row is a card, with the name of the
column beside each value. Runs and plans are shorter cards, and a tap anywhere on
one opens it. On the page of a run the output opens under the Host you tap, and a
second tap closes it. While a run waits for your decision, **Approve** and
**Reject** stay at the bottom of the screen; when the command has a **Careful**
note, they come after it instead. **In the terminal** and **Copy CLI** are left
out.

<picture>
  <source media="(prefers-color-scheme: light)" srcset="pictures/search-light.png">
  <img src="pictures/search-dark.png" alt="The search window with web typed in: three hosts, their state, and the keys to move and open." width="720">
</picture>

The search window (⌘K, or Ctrl+K) lists, before you type, the three Hosts you
opened last in this browser (**Recently opened**) and then the pages; Enter goes
back to the last Host. Typing searches Hosts, runs and pages. Signing out forgets
the opened Hosts.

With no Hosts yet, **Add host** opens a page instead of the dialog
(`/hosts/new`): the machine, its key and its labels, and beside them a summary
that says what is still missing and what happens when you press **Add the
host**. **Install an agent** opens the same page on **With an agent**, which
adds the Host and shows what to run on the machine, with a token that works once.
The page keeps the token only while it is open; for a new one use
`machinarchy hosts enroll NAME`. **curl reports a certificate problem** shows the
form for a server whose certificate the machine does not know. The page then
waits for the agent to report in. An older server shows the CLI command instead.
The dialog is for more SSH Hosts later.

With no key yet, both start with **New key**. Other people see that an owner can
make one.

**Add and test connection** adds the Host, then checks it the way
`machinarchy hosts check` does and shows the reason, such as `SSHVerified`, and
each step: address, port, host key, sign-in and executor. It stops at the first
step that fails. The executor is not tested, since that needs a command: the page
shows what the last run found and when.
The check sends no command and trusts no key. A Host whose key is not yet
approved stays unready until an owner [checks its key](#check-a-host-key). The
Host stays added when the test fails; **Test again** repeats only the test.

## Check a host key

<picture>
  <source media="(prefers-color-scheme: light)" srcset="pictures/check-key-light.png">
  <img src="pictures/check-key-dark.png" alt="The window Is this really build-01?: a command to run on the machine, the fingerprint the server saw with its last 8 characters hidden, and a field to type them." width="720">
</picture>

The first time a Host answers, an `owner` compares its key once, so no other
machine can pretend to be it later. Press **Check the key** (after the
connection test, in the setup guide, or on the Host's page), run the shown
`ssh-keygen -lf` command on the machine itself, and type the last 8 characters
of the fingerprint it prints. The page hides those characters of the key the
server saw, so they come from the machine. **Trust key** is off until they match; a Host that
presents several keys needs each one checked, because they are trusted
together. No page shows the hidden characters. A protected environment also asks
for its name. When the key is trusted the dialog waits for the sign-in and then
offers **Run uptime**. If the key differs,
press **The key doesn't match**: nothing is trusted.

A key that changed after it was trusted is never accepted in the browser. The
page shows `machinarchy hosts trust NAME --replace`; ask whoever runs the
machine before you use it.

The first run that succeeds is marked on the Hosts list and the setup guide,
until you press **Got it**. It also shows the command that saves the run as a
template.

## Pick an environment

The button at the top left names the environment whose Hosts you see. Its menu
has **All environments** and then each one with its number of Hosts and its
state: how many need you, how many are still being checked, or **All healthy**.
A protected environment has a lock: a run or a change to a Host there asks you
to type its name. **Manage environments** opens **Settings**, where the list is.
The arrow keys move in the menu, Enter picks and Esc closes it.

## Find a Host

<picture>
  <source media="(prefers-color-scheme: light)" srcset="pictures/hosts-light.png">
  <img src="pictures/hosts-dark.png" alt="The Hosts page: a panel Needs you with one host that waits for its key check and one that refuses the connection, each with its button, and the list of all hosts below." width="720">
</picture>

The **Hosts** page opens with a **Needs you** panel: one row for each Host that
waits for a key check or can't be reached, with the reason in words and its fix
button (**Check the key**, **Test connection**). The same Hosts are counted in
the sidebar, in the **Needs you** chip and on the bell. Below, the list shows how each Host is reached
(**Agent** or **SSH**), its state and when it was last seen, with the ones that
need you first; with **All environments** each row also names its environment, with
a lock for a protected one. The box in the table's head picks every Host that is
shown, and the bar with **Run on N hosts** stays in view while you scroll. The
chips narrow the list to a state, Agent or SSH. Filter by part of a name (`web`) or by a label
(`role=web`), pick an environment at the top, or press ⌘K (Ctrl+K) to jump to a
Host, a recent run (by task or ID) or a page by name. A page your role may not open says
"Your role can't open this" and has no Retry: ask an owner. Choose a name to open
the page of the Host.

A Host "Waiting for key check" cannot run anything until an owner approves its
key, in the browser or with `machinarchy hosts trust NAME`.

### When the server does not answer

A red line under the top bar says **No connection to the server**, and from when
the page is. What you see stays, but it may be old: nothing on it changes now. The
line comes some seconds after the connection is lost, on every page. You need not
reload. As soon as the server answers, the page is read again, and then the line
goes away by itself. **The server is not ready** means that the server answers but
cannot read its data, for example because its database is away.

### When you leave a form

The forms for a host, a configuration, an assignment and a pause ask **Leave
without saving?** when you typed or changed something and then press Esc or Back,
click beside the form, or follow a link. **Keep editing** leaves everything as it
was; **Discard** throws it away. When you reload or close the tab, the browser asks
in its own words. What you typed is kept nowhere else, so after **Discard** it is
gone. An unchanged form closes without a question. The Run window does not ask yet.

### The page of a Host

<picture>
  <source media="(prefers-color-scheme: light)" srcset="pictures/host-light.png">
  <img src="pictures/host-dark.png" alt="The page of web-02: it is working, two items differ from the configuration web-nginx, its last runs with their results, the configurations meant for it, and its system, kernel, processor, memory, disk and address." width="720">
</picture>

The first box says how the Host is. When something is wrong, it says why in
words, what to do next, and has **Check again**. When an item on the Host is not
as its configuration says, it names the item, and **See the drift** opens the
assignment. **Check now** tests the connection and shows each step.

- **From the import** stands under the name when an [import](#import-a-file) brought
  the Host or took it in.
- **Files on this host** lists the files that its configurations name, those that
  differ first. A path opens [its page](#files).
- **Last runs on this host** has the five newest, with a link to all of them. A
  run on more Hosts says so, because its result is that of all of them together.
- **Configurations on this host** says for each one whether the Host matches it,
  as the last check found.
- **Details** are what the Host said about itself: system, kernel, processor,
  memory, every disk and address, and [custom
  facts](../operator/observability.md#custom-facts). **Collect details** asks it
  again. That is a run like any other (`machinarchy run --do system.facts`), so it
  needs the `operator` or `owner` role, and it can wait for an approval. Over SSH
  it uses the same small helper program as every run, and copies it to the Host
  first when it is not there.
- **Conditions** is what the server stores about the Host, for a bug report.

To try it, [fix a server in the demo](https://machinarchy.github.io/machinarchy/demo/#fix):
one stopped answering, and its page leads you to the fix.

## Run a program

<picture>
  <source media="(prefers-color-scheme: light)" srcset="pictures/run-window-light.png">
  <img src="pictures/run-window-dark.png" alt="The window Run on hosts: the command systemctl restart nginx, one line that names three hosts, one sentence on how it runs, the note Needs approval with its reason, and the button Ask for approval." width="720">
</picture>

Running needs the `operator` or `owner` role. A `reader` can open the panel but
not press Run.

If the server [lets readers ask](../operator/execution.md#asking-without-the-right-to-run),
the button reads **Ask for approval** wherever your role can look, not run, and the
foot says so. An owner then sees the exact command and the Hosts and says yes or no.
You see whether it worked, not what it printed. One Host where you may not run is
enough to make the whole run a request. You can ask for a command, not for a template.
On the page of the run you can take it back with **Cancel run** or, when it failed,
**Ask again where it failed**.

1. Press **Run**, or select Hosts in the list, or press **Run a command** on
   a Host's page.
2. **What**: type a whole command, for example `df -h /var`. The list under the
   box offers the last three commands you started yourself, your team's
   [templates](#run-from-a-template) and a few commands that only look; the arrow
   keys and Enter pick one. The command is split at spaces; quotes keep words
   together. No shell reads it, so `|`, `>` and `$HOME` are plain text and the
   panel says so.
3. **Where** names the Hosts on one line. **Change** opens the list: find Hosts by
   name, tag or group, press a tag, or pick all that match. A Host that cannot
   run now stands under **Can't run now** with its status and a link to its page;
   the **(i)** there says why and what to do next.
4. **How** says in one sentence how many Hosts run at once and how long each may
   take; **Change** opens the fields. **Why (optional)** takes one line for
   whoever approves or reads the run; do not write passwords there.
5. The foot shows what will happen: the command argument by argument, how many
   Hosts and in which environment, and whether it needs approval. Then press
   **Run on N hosts** or **Ask for approval**. A command that can cut the
   connection or cannot be undone, such as `reboot`, `rm -r`, `mkfs` or stopping
   `ssh`, has a yellow **Careful** note there. The note is a hint: it blocks
   nothing, and a command without it is not safe because of that.

**Needs approval** gives the reason, and the **(i)** beside it says who can answer
and how long the run waits. Where no rule asks, the switch **Ask for approval
first** holds the run for another owner all the same. When nobody else could say
yes, the panel says so before you press. If the server cannot tell in advance,
for example an older one, the panel says that and blocks nothing: the server
decides when you press.

**Copy as CLI** copies the matching `machinarchy run` command; a phone does not
show it.

After you press the button, the same panel follows the run:

- **Waiting for approval** says who can say yes and until when. Nothing has
  started. **Copy a link for them** copies the address of the run's page.
  **Cancel the run** takes you back to the filled-in form.
- **Running on N hosts** has a line for each Host and the output as it comes. You
  can close the panel: the run goes on. **Cancel the run** stops it; the panel
  stays and shows which Hosts were done and which stopped. **Live updates are
  paused** means that the server has not answered for 5 seconds; what you see may
  be old until the line goes away by itself.
- **Done on N hosts** shows the same answer only once, with the names of the Hosts
  that gave it.
- **Failed on N of M hosts** has a card for each kind of failure: the Hosts, the
  exit code, what happened, and the output with the errors first. Hosts where it
  worked are one line that opens. **Nothing started** means that no Host got the
  command.
- **Result unknown**, in yellow, means that the command may have run there. It does
  not count as failed. Look at the Host before you run it again.
- **You may not see the output** stands where the output is kept from you, for
  example because somebody took your role away while the command ran. It may have
  printed something, so such Hosts are never said to have answered the same.
- **Rejected**, **Nobody answered in time** and **This run was cancelled** say that
  nothing ran.

**Retry on N hosts** fills in the form again with the Hosts that failed or timed
out. Hosts with an unknown result, cancelled Hosts and Hosts that are no longer
managed are left out and named. You can take Hosts out or change how it runs; with
another command or another Host it is an ordinary new run. **Run something else**
goes back to the form, still filled in.

- **Show the output while it runs** (on by default) makes the run
  [detached](../operator/execution.md#detached-execution). It is always on for a
  time limit over 15 minutes.
- A Host reached through an agent runs capabilities, not programs. The panel
  names such Hosts under **Left out** and you can press Run only after you tick
  **Leave N hosts out and run on M**. The page of the run names them again.
- A run on a protected environment names it and asks you to type its name before
  you can press Run.
- If you are the only owner, the panel leads to the page of a waiting run, where you
  confirm it with a fresh code.
- A run that needs a second person waits (see [run
  approval](../operator/execution.md#run-approval)). An owner sees it at the
  bell. Machinarchy sends no message, so to be quicker press **Copy a link for
  them** and send it to them yourself: it opens the page of the run, where they approve
  or reject it after signing in. In the CLI it is `machinarchy run ID --approve`.
- If no answer came, the run may have been created all the same. Press **Run on
  N hosts** again without changing anything: it does not run twice. After a
  change, or after closing the panel, it is a new run.
- Closing the panel does not stop the run. Read it later with
  `machinarchy run ID`.

## Approve or reject

<picture>
  <source media="(prefers-color-scheme: light)" srcset="pictures/approve-phone-light.png">
  <img src="pictures/approve-phone-dark.png" alt="Approvals on a phone: olena asks to run systemctl restart nginx on three hosts in production, the reason, and the buttons Approve run and Reject." width="320">
</picture>

**Approvals** lists the runs and configuration applies that wait for a second
person ([run approval](../operator/execution.md#run-approval)); a waiting run's
page has the same buttons. Each shows who asked, the Hosts and their environment
(with a lock when it is protected), how long is left, the reason if one was given,
and the program with its arguments and its **Careful** note (for a workflow at each step that needs one), or, for an apply, each item's desired state and
what the plan observed on each Host. Control characters are spelled out as
`\u{…}`. Hosts with the same finding are named together: first those that
**Would change**, last those that are **Already right**. An apply split into
several runs is decided one run at a time. **In the
terminal** opens the commands that do the same.

**Somebody may only look** is the first line of a run whose author has no right to run
it, with the environments. Your yes starts this one run as it is shown and gives them
no right to run more. Several requests of one person stand together; you decide each by
itself. It can also appear on a run that waited for another reason, when its author lost
the role or a Host moved. If that happens while you look, **Approve** is refused once,
and the page shows the new reason.

**Rollouts** that wait for a decision show the Hosts by batch, each item's
desired state and what the plan observed on each Host. A rollout with a canary
is approved twice: stage 1 covers the canary only, stage 2 the other Hosts once
the canary has run. Rejecting at stage 1 ends it with nothing sent; at stage 2
the canary Hosts stay changed. Whoever started or last resumed a rollout cannot
decide it. If the plan's results are no longer all there, it can only be
rejected.

**If you are the only owner**, nobody else can say yes. What you asked for then waits
for you, with a field for a code from your authenticator app and **Confirm and run**
in place of **Approve run**. The history says *confirmed by the only owner*, not
approved. As soon as there is a second owner, they decide. For 7 days after an owner
was removed or lost the role, you cannot confirm; the page says from when. Preparing
a host always needs a second person
([details](../operator/execution.md#a-workspace-with-one-owner)).

It also lists two more kinds, checked once a minute:

- **Workflow runs** that wait before their first step or at an `approval` step:
  the Hosts by batch and every step of the pinned version with its command; an
  `apply` step also shows each item and what its plan observed. Approve or
  reject; rejecting ends the run and keeps what it already changed. If a step's
  plan is gone, the run can only be rejected.
- **Enforcement** of an assignment that has no approval, or an outdated one: the
  revision's items and the Hosts that match now. Approve only; until then it
  records drift and applies nothing. Only an `owner` who did not last change the
  assignment can approve.

The page reads at most 50 workflows, the newest 100 runs of each, and 50 enforce
assignments, and says so when it did not check everything; use
`machinarchy workflows runs NAME` or `machinarchy assignments show NAME` then.

The bell at the top counts the approvals that wait for you together with Hosts
that need you, such as a key to check, and schedules that need you. What you started yourself, a workflow run you resumed, and enforcement of an
assignment you changed last, is not counted: it waits for someone else and is
under **Your requests** in **Approvals**.

It opens a panel with three groups, **Hosts**, **Schedules** and **Approvals**,
each with up to
five rows and **See all**. A Host row says why it needs you in a few words, when
it was last checked, and has one button: an owner can **Check the key** of a new
Host from there, others open its page. An approval row names the kind of run and
the number of hosts, or the workflow or assignment; **Review** opens
**Approvals**. Nothing is approved from the bell, because the exact command is
not shown there. A schedule is there when it is suspended, when its last time was
refused or missed, or when its latest finished run failed; **Open the run** goes
to that run. A later run that works takes it away, and a schedule you disabled is
left out. A list that could not be read is said in the panel. The frame and
**Approvals** fit a phone's screen, so a second owner can decide from one.

Only an `owner` who did not start the run can approve or reject it; others see
the buttons disabled. **Approve** stays disabled while the changes are loading,
and when the plan no longer holds them: reject and plan again. If someone else
decided first, or the request expired, the page says so.

An owner who set up the account that asked cannot approve its requests for 7
days, and accounts that one person set up cannot approve for each other
([accounts one person set up](../operator/execution.md#run-approval)). After
**Approve** the card shows the server's answer above the buttons: who set up
which account, and from which day and time (UTC) it works. **Reject** works at
once, and so does another owner's approval.

## Read configurations and assignments

The **Configuration** pages read, and an owner or an operator can create a
configuration and publish a new revision of one, create and change an assignment,
and pause and resume it, make a plan and apply it (ADR-110); a reader sees those buttons disabled. Everything else here is changed in the CLI, and each page
shows the command to copy.

<picture>
  <source media="(prefers-color-scheme: light)" srcset="pictures/plan-light.png">
  <img src="pictures/plan-dark.png" alt="A plan: 4 to change, 5 already right, on 3 hosts. Each row names the item, what it is now and what it would be, and the hosts. Below is the button Apply." width="720">
</picture>

- **New configuration** and **New revision** take the document as YAML or JSON
  text and send what `machinarchy configs create` and `configs publish` send.
  The server checks the document and shows its answer beside the box. A new
  revision is refused when someone published since you opened the page. A secret
  is named in the document, never typed. Nothing changes on a host until an
  assignment uses the revision and a plan is applied.

- **New assignment** and **Change** (on an assignment's page) pin a revision to
  hosts: a tag selector, host names, groups, exceptions or every host, and the
  most hosts it may match. As in the CLI you preview the hosts first; the page
  sends the hash of what you saw, so a rule that matches other hosts by then is
  refused. **Change** replaces the whole definition and is refused when someone
  changed the assignment since you opened it. **Pause** sets a suppression (now,
  all hosts or one) or a maintenance window with a reason, which is audited;
  **Resume** ends a pause. The server answers every refusal, and the command
  that does the same is shown in the form. The owner-only approval of enforcement
  stays in the CLI, and nothing changes on a host until a plan is applied.

- **Make a plan** (on an assignment's page) observes the hosts and changes none;
  it opens the plan, which you read while it is pending. What would change comes
  first, one row for each change with its Hosts, so the same change on 50 Hosts
  is one row. When the text of a file differs, the row says `content: different`:
  the text itself is never shown, because it can hold a secret. What is already
  right is folded away below it. **Apply…** (on a
  complete plan that found a drifted item; a plan also says which hosts could not
  be checked, why, and what to do) asks once with the counts and sends
  the plan's hash, as `machinarchy assignments apply` does, so it is refused if
  the hosts changed since. A protected environment asks you to type its name.
  The approval policy applies as in the CLI: when the runs are held, the page
  says an owner other than you decides on Approvals, and nothing changes before.
  Rollouts in batches (`--batch-size`) stay in the CLI. Every plan and apply is
  audited as from the CLI. After an apply the page says for each host whether it
  worked and which item failed.

- **Configurations** lists each configuration with its latest revision. Pick one
  to see its items (type, name and what it should be), its revisions (when, and
  the Git commit and reviewers when the publisher gave them), the canonical
  document, and the assignments that use it. A revision never changes. Under
  **Revisions**, "What changed" shows which lines differ between two of them:
  `-` is only in the first, `+` only in the second, or "No difference". A
  `reader` sees what each item is about, such as the path of a file, but neither
  its text nor what changed.
- **Assignments** lists each assignment with its revision, mode, hosts and the
  state of its latest drift check. Open one to see each host (matches, differs,
  could not check), click an item that differs to see what it should be and what
  a plan found, and read its pauses with the `machinarchy assignments resume`
  command for each. Items that enforcement gave up on are listed with why.

- **Policies** lists each config policy; pick one to read the rules of a
  revision as sentences, whether it only reports or stops changes, the document as
  published, and the list of revisions. An assignment's page also
  lists the policy decisions made for it (allowed or blocked, by which rule, and
  which hosts were blocked).
- **Compliance** shows a built-in baseline's report: pass, fail or unknown per
  host and check, with counts per environment. It is computed when you open it
  and contacts no host; when it says it is incomplete, read the reason before
  trusting the counts. What fails is shown first; the buttons above the hosts show
  the rest. "Show more hosts" reads the next page.

- **Workflows** lists each workflow; pick one to read the stages of its latest
  version, what each step does (a reader sees no arguments) and its recent runs.
- **Templates** lists each template with its latest revision. **Run…** opens the
  Run panel on it. Owners and operators can also compare two revisions of a
  template there.
- **Schedules** and **Groups** are read-only lists: a schedule's timetable, in
  words where that is exact and always as cron, its next and last firing (a link to
  its run) and who it runs as; groups with the tags they pick by and included
  groups, plus which host depends on which.
- Creating, changing, enabling and deleting are done in the CLI; each page shows
  the command.

A reader can see all of it. It needs `inventory:read` and `operations:read`,
as the CLI does; the page shows no secret value, only references.

## Import a file

**Configuration**, **Imports** does what `machinarchy import` does, with the same
file ([what stands in it](import.md)). It needs the role operator, in one
environment at least.

1. Press **Import a file** and choose the file, together with the files that it
   names (`contentFile:` and `file:`), or drop them there. One that is missing is
   named. A file that the import does not name is not sent.
2. **See what it would do** shows the list: what is new, what changes with the
   lines that differ, and what is no longer in the file. Nothing is saved yet. When
   something is wrong, every mistake is listed with its line.
3. **Save**. For a protected environment you type its name. No server is changed;
   the page then says what is left to do.

The page of an import shows its numbers and what belongs to it. **Go back to it**
brings the file of an earlier number in again, **Get the file** writes down how it
is now, and **Remove this import…** takes out of Machinarchy what it brought, after
a list and after you type its name. Hosts, templates, configurations and
assignments say which import they belong to.

## Files

**Configuration**, **Files** lists every file that a configuration names: where it
is in use, on how many Hosts, and whether the last check found it as it should be.
Machinarchy reads no other files on a Host. Pick one for its text, what changed in
it, and who changed it. A `reader` sees no text, and a text that comes from a
secret is never shown.

## Follow a run

<picture>
  <source media="(prefers-color-scheme: light)" srcset="pictures/run-failed-light.png">
  <img src="pictures/run-failed-dark.png" alt="The page of a run that partly failed: who asked, who approved it and why, the failed host first with what it printed, and the button Retry failed hosts." width="720">
</picture>

**Runs** in the sidebar lists the workspace's runs, newest first: what ran (the
template's name or the command), on how many Hosts and their states, who asked
and how long it took. The bell, Approvals and the search (⌘K) name runs the same
way, and the search finds a run by its command. Only an owner sees the names of
other people; **Show older runs** reads further back. **Running**,
**Waiting** and **Failed** search all runs, and **Host**, **From** and **To**
narrow the list to one Host and to days in your time zone (a `+` after a count
means there are older runs not loaded). The filter is in the address, here and
on **Hosts**, so a link opens the same list and Back returns. Choose a run to
open its page (the panel's **Open the run page** does the same): who asked, who
approved or rejected it and when, and in which environment its Hosts are. **The
exact command** shows it argument by argument, with its limits. **Cancel run**
stops one that has not finished. Work the server starts by itself, such as a
drift check, is listed under **Machinarchy**. **Run again** on a finished run of
a program opens the panel with the same Hosts, command, time limit and Hosts at
once; a run from a template is repeated as its command.

The Hosts of the run are on the left; the state, exit code and output of one of
them are on the right, updated while the run goes on. The page opens on the first
Host that failed, with what happened and what to do next. Choose another one, or
go through the list with the arrow keys; the address keeps your choice, so a link
opens on the same Host. From 9 Hosts on, Hosts with the same state, exit code and
output are one row, such as "47 hosts, Done", and the failed ones come first.
**Group same results** turns this on and off, and **Which 47 hosts** names them
all. The details of a Host are a table; **As the host sent it** has the answer
itself.

**Copy** takes the output as it is shown, and says so when part was not kept; a
browser allows it only over HTTPS or on `localhost`. **Find** marks a word in it,
without case, and Enter goes to the next match. The server keeps a bounded part
of each output and clears old output; the page says when part is missing.

A `reader` sees runs, states and exit codes, but no output, and "Command hidden"
in place of a command that no template named. What they asked for themselves they see
with its command.

### Retry failed hosts

A finished run with failed or timed-out Hosts has **Retry failed hosts**. It
shows the command and the Hosts, and starts a new run only when you press **Run
on N hosts**; the old run is not changed. Hosts whose outcome is unknown (`Lost`,
`Interrupted`) and cancelled Hosts are listed and left out, because the command
may already have run there; to include them, use
`machinarchy run ID --retry-failed` with `--include-unknown` or
`--include-cancelled`. Hosts that are no longer managed are left out too. The
new run keeps the program, time limit and number of Hosts at once, not a retry
policy or a template name. Each run's page links the other. Retrying needs the
`operator` or `owner` role.

## Run from a template

A run template is a saved, named program with parameters and, usually, default
Hosts. Owners and operators create them with `machinarchy templates` (see
[commands](commands.md)). The box under **What** lists them and finds them by
name.

Pick a template, fill in its parameters and press **Run on N hosts**. Where the
template names the values a parameter may have, pick one from the list. With no
Host chosen, the run goes to the template's default Hosts, which the panel
lists; if they change before you press the button, the run is refused and the
list is read again. Add a Host to choose your own instead. The run records the
template's name and the revision shown.

A template that retries failed Hosts starts with **Show the output while it runs**
off, because a watched run cannot retry.

A `reader` sees each template's name, description and revision, but not what it
runs, and cannot run it.

## Invite people

<picture>
  <source media="(prefers-color-scheme: light)" srcset="pictures/members-light.png">
  <img src="pictures/members-dark.png" alt="The page Members: three people with their roles, and beside them the form Invite someone with a username, the roles Reader and Operator, and the button Make a link." width="720">
</picture>

An owner opens **Settings** (the gear) and then **Members**: who can sign in, what
they may do, and who has not joined yet.

1. Under **Invite someone**, give the username and choose **Reader** (looks,
   changes nothing) or **Operator** (also runs commands and applies plans).
2. Press **Make a link**, copy it and send it to that person, where only they
   read it: whoever opens it first gets the account. It works once, for 24 hours,
   and you see it only now. If it gets lost, **New link** in the list makes another
   one, and the old one stops working.
3. They open it and choose their own password. The list then no longer says **Has
   not joined yet**.
4. To let them say yes to changes, make them an **Owner** in the list. The page
   says from when they can approve yours: at once on the server's first day, later
   after 7 days ([why](../operator/execution.md#run-approval)).

The role in the list can be changed at any time; the page asks once more and says
what the new role may do. **Remove** takes the access away and stops the person's
API tokens, after you type the name. The only owner can be neither removed nor
given a smaller role.

Two things stay in the CLI: sending an invitation by email (`machinarchy members
invite`, which needs a [mail server](../operator/settings.md)) and a role in one environment only
(`machinarchy members env`). Invitations sent by email are listed here until they
are used, and can be taken back.

### Who may do what

Under the list of members, an owner sees each person and each API token with the
role that counts in every environment, and what each role may do. It only shows.
The CLI has the same as `machinarchy rights`.

Everybody else finds their own rights in **Settings**, **Workspace**, **See your
own rights**, or on the page of their account.

## Settings

**Settings** has three pages. **Workspace** shows who you are, your role, the
number of Hosts and the environments, and where secrets and the audit trail are:
an owner sees the CLI command, anyone else sees who to ask. Secret values are
never sent to the browser. **Members** is for owners ([above](#invite-people));
anybody else sees [their own rights](#who-may-do-what) there.
**Server** shows the release and whether the server is ready; build details,
uptime, queue and database state are not shown yet.

## If a run cannot start

For each host that failed, the run says what happened, whether the command
ran, and the next step; a host's page does the same for its conditions.

`executor_unavailable` or `detached_unsupported` on an SSH Host means the server
has no executor builds. The server image has them; a server built from source
needs [`MACHINARCHY_EXECUTOR_DIR`](../developer/getting-started.md#run-programs-on-ssh-hosts).
