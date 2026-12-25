import { Link } from "react-router";
import { useShell } from "../components/Frame";
import { Icon, type IconName } from "../components/Icon";

// Every page name in one sentence each, in the order a person meets them.
const groups: { title: string; about: string; words: { word: string; to?: string; icon?: IconName; is: string; example: string }[] }[] = [
  {
    title: "Run a command",
    about: "You ask, you see it first, someone says yes, it runs.",
    words: [
      { word: "Host", to: "/hosts", icon: "hosts", is: "One Linux machine Machinarchy can reach, over SSH or through an agent on it.", example: "web-01" },
      { word: "Environment", is: "A place hosts live in. A protected one has a lock and asks for its name before anything runs there.", example: "production" },
      { word: "Label", is: "A word on a host, so that you can pick many at once.", example: "role=web" },
      { word: "Run", to: "/runs", icon: "runs", is: "One command on one or many hosts, with who asked, who said yes and what each host answered.", example: "systemctl restart nginx on 3 hosts" },
      { word: "Approval", to: "/approvals", icon: "approvals", is: "The yes of a second owner, for the runs your rules name. Nobody approves their own.", example: "olena asks, maria says yes" },
    ],
  },
  {
    title: "Do it again without typing",
    about: "For what your team does every week.",
    words: [
      { word: "Template", to: "/templates", icon: "templates", is: "A saved command, with the parts a person may fill in.", example: "restart one service" },
      { word: "Group", to: "/groups", icon: "groups", is: "A name for hosts you often pick together. New hosts with the label join by themselves.", example: "web: everything with role=web" },
      { word: "Schedule", to: "/schedules", icon: "schedules", is: "A run that starts by itself at a set time.", example: "look at the disks every morning at 6" },
      { word: "Workflow", to: "/workflows", icon: "workflows", is: "Several steps in order, a few hosts at a time.", example: "take out, restart, check, put back" },
    ],
  },
  {
    title: "Keep machines the way they should be",
    about: "You write down how a host should look; Machinarchy tells you when it differs.",
    words: [
      { word: "Configuration", to: "/configurations", icon: "configuration", is: "What a host should have: files, packages, services. Each change is a new revision.", example: "nginx is installed and running" },
      { word: "Assignment", to: "/assignments", icon: "assignments", is: "Which hosts a configuration is for.", example: "nginx-web on role=web" },
      { word: "Drift", is: "A host that no longer looks as written down.", example: "somebody edited web.conf by hand" },
      { word: "Plan", to: "/plans", icon: "plans", is: "What would change on each host. It looks and changes nothing.", example: "2 files on 3 hosts" },
      { word: "Apply", is: "Doing what a plan says, after a yes where one is needed.", example: "the 2 files are written" },
      { word: "Rollout", to: "/rollouts", icon: "rollouts", is: "An apply in batches: a few hosts first, the rest when they are fine.", example: "1 host, then 10 at a time" },
      { word: "Policy", to: "/policies", icon: "policies", is: "A rule for configurations. It reports, or it stops the change.", example: "nothing touches /etc/ssh" },
      { word: "Compliance", to: "/compliance", icon: "compliance", is: "Whether hosts keep a ready-made list of good settings.", example: "no telnet server" },
    ],
  },
];

export function Words() {
  const { environments } = useShell();
  return (
    <div className="page">
      <header className="page-head">
        <div>
          <h1 className="title">The words used here</h1>
          <p className="small muted">Start with the first five. The others can wait until you need them.</p>
        </div>
        <Link to="/start" className="btn">
          Open the setup guide
        </Link>
      </header>
      {groups.map(({ title, about, words }) => (
        <section key={title} className="card words" aria-label={title}>
          <header>
            <h2 className="heading">{title}</h2>
            <p className="small muted">{about}</p>
          </header>
          <dl>
            {words.map(({ word, to, icon, is, example }) => (
              <div key={word}>
                <dt>
                  {icon && <Icon name={icon} size={18} />}
                  {to ? <Link to={to}>{word}</Link> : word}
                </dt>
                <dd>
                  {is} <span className="small muted">For example: {word === "Environment" ? (environments.find((e) => e.protected)?.name ?? example) : example}.</span>
                </dd>
              </div>
            ))}
          </dl>
        </section>
      ))}
    </div>
  );
}
