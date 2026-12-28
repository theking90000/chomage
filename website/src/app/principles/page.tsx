import { ReconciliationLoop } from "@/sections/story/ReconciliationLoop";
import { Story, Intro, Feature, Gallery, Art, Exit } from "@/sections/story";
import { Power } from "@/sections/story/Power";

export const metadata = {
  title: "Principles — Chomage",
  description:
    "See how Chomage checks your servers, makes repairs and knows when to stop.",
  alternates: { canonical: "/principles" },
};
export default function Principles() {
  return (
    <Story>
      <Intro
        label="Principles"
        title="Start with"
        accent="the outcome."
        text="Tell Chomage what you want. It works out what needs to change."
        art="focus"
        points={["Observe", "Verify"]}
      />
      <Feature
        id="first"
        number="01"
        label="Observation"
        title="Look first."
        text="Your website should be online. What’s happening on the server?"
        scene="diagnosis"
        tone="ice"
        reverse
      >
        <Art name="pulse" />
        <ol>
          <li>Server reachable</li>
          <li>Site installed</li>
          <li>Site stopped</li>
        </ol>
      </Feature>
      <Feature
        number="02"
        label="Repair"
        title="Just the missing piece."
        text="The server is running. Only the website needs a restart."
        scene="repair"
      >
        <Art name="claw" />
        <span className="pin">Starting site</span>
      </Feature>
      <ReconciliationLoop />
      <Power />
      <Feature
        number="05"
        label="Rest"
        title="All good? Do nothing."
        text="When everything matches your plan, Chomage leaves your server alone."
        reverse
        scene="night"
      >
        <Art name="moon" />
      </Feature>
      <Gallery
        number="06"
        label="Boundaries"
        title="Know when to stop."
        variant="limits"
        items={[
          [
            "router",
            "Out of reach",
            "An offline server can’t tell us what’s missing.",
          ],
          ["vault", "Your call", "Erasing a disk needs your approval."],
        ]}
      />
      <Exit
        title="That’s reconciliation."
        link="Meet the team"
        href="/architecture"
        art="studio"
      />
    </Story>
  );
}
