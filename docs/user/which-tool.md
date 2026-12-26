# Which tool when

Machinarchy, Ansible, Rundeck and plain SSH overlap, and none of them is right
for everything. This page says when to take which one, and what the others do
better. It was written by the people who make Machinarchy: every statement about
another product has a number that leads to its source, and all sources were read
on 2026-12-26. Is something wrong or out of date?
[Tell us](https://github.com/machinarchy/machinarchy/issues).

## In short

| You want to | Take |
|---|---|
| Look at one server, or work on it with your own hands | Plain SSH |
| Set up servers from nothing, or manage more than files, packages, services and accounts | Ansible |
| Manage Windows, network devices or cloud services | Ansible |
| Give other teams a button for a job that has many steps or uses many systems | Rundeck |
| Have a second person agree to the exact command, and the hosts, before it runs | Machinarchy |
| See what differs on each host, and have exactly that approved and applied | Machinarchy |

They also work together. Many teams will keep Ansible for building servers and SSH
for emergencies, and put Machinarchy in front of the changes in between.

## Plain SSH

**Take it when** you are one or two people with a few servers, or when you have to
look around on a machine.

**What it does better**

- It gives you a shell on the host. Machinarchy never does: it runs one program
  with its arguments.
- It needs no other server. Machinarchy is one more thing to run and to update.
- It reaches hosts through a jump host, with `ProxyJump` [1]. Machinarchy can't yet.

**Where it gets hard:** who may do what is set on each host. The SSH server can
force one command for a user [2], and `sudo` can limit commands and record what they
print [3]. That is strong, but you keep it the same on every host yourself.

**Machinarchy adds** one place that shows the command and the hosts first, can ask a
second person, and keeps who asked, who agreed and what happened. It still uses SSH
to reach the hosts, and `machinarchy hosts import ~/.ssh/config` reads the ones you
have.

## Ansible

**Take it when** you describe whole servers as code, or manage more than Linux hosts.

**What it does better**

- It can do far more. Its list of collections has ones for AWS, Azure, Google Cloud,
  VMware, Cisco devices and databases [4]. A configuration in Machinarchy has files,
  directories, packages, services, users and groups, and nothing else.
- It manages Windows too [5].
- It installs on one machine, and needs no agent, no database and no daemon [6].
  Machinarchy is a server with a database, and its configurations need a small
  helper on each host.
- A task can run only when something changed, for example to restart a service after
  its file changed [7]. Machinarchy can't do that yet.
- It reads its list of hosts from other systems, such as a cloud [8].

**It also has** a preview: check mode reports what would change and diff mode shows
the difference, for the modules that support them [9]. It can work through the hosts in
batches [10]. With Red Hat Ansible Automation Platform, a workflow can wait for an
approval between two playbooks. Anybody who may run that workflow may give it [11].

**Machinarchy adds** that the plan itself is what gets approved: a host that changed in
the meantime is refused, and nobody approves their own request. It keeps looking for
differences after the change. `machinarchy hosts import inventory.ini` reads the hosts
of an inventory; playbooks can't be imported.

## Rundeck

**Take it when** people without access to the servers should start jobs that you have
prepared, above all when a job has many steps or uses many systems.

**What it does better**

- Its jobs do more: they run commands and scripts, copy files, call other jobs and run
  Ansible playbooks [12]. A Machinarchy workflow only has steps that Machinarchy
  itself can run.
- It has plugins for other systems. The ones for Jira, ServiceNow and VMware are in the
  commercial edition [12].
- It connects to LDAP and Active Directory [13]. Machinarchy has no single sign-on yet.
- You can buy support, high availability and single sign-on through its commercial
  editions [14]. Machinarchy is a young project without paid support.

**It also has** schedules, access rules, and a history of who ran what [13].

**Machinarchy adds** the second person: a run can wait until an owner who did not start
it says yes to that command on those hosts. Among the steps that Rundeck lists for its
jobs [12] we found none that waits for a person; a plugin that is not on that list may
do it. Changes of files, packages and services go through the same approval.

## When Machinarchy is the wrong choice

- Your hosts are not Linux on amd64 or arm64.
- You need a shell, pipes or scripts typed into a form. Machinarchy runs programs from
  a list that you allow.
- You have thousands of hosts. The server was measured with 100.
- You need something that has been stable for years. Machinarchy is at version 0.x,
  and a release may change how something works.

The whole list: [What it can't do yet](../../README.md#what-it-cant-do-yet).

## Sources

All read on 2026-12-26.

1. OpenSSH, [ssh_config(5)](https://man.openbsd.org/ssh_config), `ProxyJump`
2. OpenSSH, [sshd_config(5)](https://man.openbsd.org/sshd_config), `ForceCommand`
3. Sudo, [sudoers(5)](https://www.sudo.ws/docs/man/sudoers.man/), `Cmnd_Spec_List` and `log_output`
4. Ansible, [Collection index](https://docs.ansible.com/projects/ansible/latest/collections/index.html)
5. Ansible, [Managing Windows hosts](https://docs.ansible.com/projects/ansible/latest/os_guide/intro_windows.html)
6. Ansible, [Installing Ansible](https://docs.ansible.com/projects/ansible/latest/installation_guide/intro_installation.html)
7. Ansible, [Handlers](https://docs.ansible.com/projects/ansible/latest/playbook_guide/playbooks_handlers.html)
8. Ansible, [Working with dynamic inventory](https://docs.ansible.com/projects/ansible/latest/inventory_guide/intro_dynamic_inventory.html)
9. Ansible, [Check mode and diff mode](https://docs.ansible.com/projects/ansible/latest/playbook_guide/playbooks_checkmode.html)
10. Ansible, [Strategies](https://docs.ansible.com/projects/ansible/latest/playbook_guide/playbooks_strategies.html), `serial`
11. Red Hat, [Ansible Automation Platform 2.5, workflow job templates](https://docs.redhat.com/en/documentation/red_hat_ansible_automation_platform/2.5/html/using_automation_execution/controller-workflow-job-templates), "Approval nodes"
12. Rundeck, [Plugins list](https://docs.rundeck.com/docs/manual/plugins/full-list.html)
13. Rundeck, [Introduction](https://docs.rundeck.com/docs/about/introduction.html)
14. Rundeck, [Rundeck and the commercial products](https://www.rundeck.com/community-vs-enterprise)
