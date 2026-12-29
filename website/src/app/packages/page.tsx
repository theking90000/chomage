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
          ["apps", "Flux", "Install Flux in your cluster."],
          ["git", "Git", "Read a saved version of your setup."],
        ]}
      />
      <ScrollScene kind="assembly">
        <div className="wrap interlude">
          <div className="side">
            <Kicker number="02">Combinations</Kicker>
            <h2>Better together.</h2>
            <p>
              A distribution combines packages. One prepares your servers from
              your computer. Another runs inside your cluster.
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
        text="A network gives your server an address. Chomage uses it to reach the server and check its setup."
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
