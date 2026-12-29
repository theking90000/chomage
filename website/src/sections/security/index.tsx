import Link from "next/link";
import { Icon } from "@/components/Icon";
import { Kicker } from "@/components/Kicker";
import "./security.css";

const roles = [
  {
    actor: "You",
    title: "Hold the master key",
    description: "You approve new servers and decide who gets access.",
    icon: "obj8",
  },
  {
    actor: "Automation",
    title: "Run the apps",
    description:
      "Each helper gets its own permissions. Server admin keys stay with you.",
    icon: "obj5",
  },
  {
    actor: "Git editor",
    title: "Check every change",
    description:
      "Only the editor can save changes to Git from inside the system.",
    icon: "obj3",
  },
];

export function Security() {
  return (
    <section
      className="block wrap"
      id="security"
      aria-labelledby="security-title"
    >
      <div className="head spread">
        <div>
          <Kicker number="08">Security &amp; recovery</Kicker>
          <h2 id="security-title">Who holds the keys?</h2>
        </div>
        <p>Your master key stays on your computer.</p>
      </div>
      <div className="safe">
        {roles.map(({ actor, title, description, icon }) => (
          <article key={actor}>
            <i aria-hidden="true" className={`icon ${icon}`} />
            <div className="kicker">{actor}</div>
            <h3>{title}</h3>
            <p>{description}</p>
          </article>
        ))}
      </div>
      <div className="recover spread">
        <p>
          <b>New workstation?</b> Recover your keys with your private Git copy
          and master password. Back up app data separately.
        </p>
        <Link
          prefetch={false}
          className="more"
          href="/docs/resources/credentials.chomage.dev/identity"
        >
          Recovery guide <Icon name="out" />
        </Link>
      </div>
    </section>
  );
}
