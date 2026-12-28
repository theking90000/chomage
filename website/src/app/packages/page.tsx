import { Story, Intro, Feature, Gallery, Art, Exit } from "@/sections/story";
import { ScrollScene } from "@/sections/story/Scene";
import { Kicker } from "@/components/Kicker";
import { repository } from "@/lib/links";
export const metadata = {
  title: "Packages — Chomage",
  description:
    "Choose what Chomage looks after, from a home server to a private cloud.",
  alternates: { canonical: "/packages" },
};
export default function Packages() {
  return (
    <Story>
      <Intro
        label="Packages"
        title="Make it"
        accent="yours."
        text="Choose what Chomage looks after. Add more as you grow."
        art="case"
        points={["Networks", "Machines"]}
      />
      <Gallery
        id="first"
        number="01"
        label="Packages"
        title="Pick the pieces you need."
        variant="inventory"
        items={[
          ["machines", "Machines", "Prepare and maintain servers."],
          ["networks", "Networks", "Link your machines privately."],
          ["apps", "Applications", "Run your favorite services."],
          ["git", "Git", "Keep a history of your setup."],
        ]}
      />
      <ScrollScene kind="assembly">
        <div className="wrap interlude">
          <div className="side">
            <Kicker number="02">Combinations</Kicker>
            <h2>Better together.</h2>
            <p>
              Combine machines, networks and apps to build your own private
              cloud.
            </p>
          </div>
          <div className="parts">
            <Art name="machines" />
            <Art name="networks" />
            <Art name="apps" />
            <Art name="cluster" />
          </div>
        </div>
      </ScrollScene>
      <Gallery
        number="03"
        label="Inspiration"
        title="What would you build?"
        variant="places"
        items={[
          ["house", "A home server", "Keep family photos close to home."],
          ["router", "A private network", "Reach home from your laptop."],
          ["cluster", "A cluster", "Manage several servers from one place."],
        ]}
      />
      <Feature
        number="04"
        label="Behind the scenes"
        title="How the pieces fit."
        text="Each helper can run on its own. Bring them together to share what they know."
        reverse
        scene="workbench"
        tone="ice"
      >
        <Art name="studio" />
        <span className="pin">Shared work</span>
      </Feature>
      <Exit
        title="What would you add?"
        href={repository}
        link="Join us on GitHub"
        art="belt"
      />
    </Story>
  );
}
