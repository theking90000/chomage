import { Story, Intro, Feature, Gallery, Art, Exit } from "@/sections/story";
import { ScrollScene } from "@/sections/story/Scene";
import { Kicker } from "@/components/Kicker";

export const metadata = {
  title: "Architecture — Chomage",
  description: "How machines, networks and applications share a configuration.",
  alternates: { canonical: "/architecture" },
};
export default function Architecture() {
  return (
    <Story>
      <Intro
        label="Architecture"
        title="One shared"
        accent="configuration."
        text="Chomage reconciles your servers with the configuration in Git."
        art="studio"
        points={["Git", "Your server"]}
      />
      <Gallery
        id="first"
        number="01"
        label="The workshop"
        title="What Chomage manages."
        variant="crew"
        items={[
          ["claw", "Machines", "Keep each server ready."],
          ["dish", "Networks", "Connect your machines."],
          ["belt", "Kubernetes", "Keep your apps running."],
        ]}
      />
      <Feature
        number="02"
        label="Cooperation"
        title="A network by name."
        text="Describe a network once. Each server can use its own address on that network."
        scene="switchboard"
        reverse
      >
        <Art name="phone" />
        <span className="pin">Home address</span>
        <span className="pin">Paris address</span>
      </Feature>
      <Feature
        number="03"
        label="Your cluster"
        title="One cluster. Two sites."
        text="A server at home and a rented server share a private network and a cluster identity."
        scene="twins"
        tone="ice"
      >
        <Art name="web" />
        <Art name="house" />
        <Art name="rack" />
        <svg viewBox="0 0 100 80" aria-hidden="true">
          <path d="M50 20V42H21V61H79V42H50" />
        </svg>
      </Feature>
      <ScrollScene kind="handover">
        <div className="wrap">
          <div className="head spread">
            <div>
              <Kicker number="04">Reconciliation</Kicker>
              <h2>One configuration.</h2>
            </div>
            <p>
              Your computer provisions the machines. The operator keeps Chomage
              and Flux running inside Kubernetes.
            </p>
          </div>
          <div className="transfer">
            <Art name="notebook" />
            <Art name="closed" />
            <Art name="cluster" />
            <i />
            <div>
              <Art name="machines" />
              <Art name="networks" />
              <Art name="apps" />
            </div>
          </div>
        </div>
      </ScrollScene>
      <Feature
        number="05"
        label="Growth"
        title="Room to grow."
        text="Start at home. Add a rented server in another city when you need more space."
        scene="growth"
        reverse
        tone="cream"
      >
        <Art name="house" />
        <span className="pin">At home</span>
        <span className="pin">Paris</span>
        <Art name="rack" />
      </Feature>
      <Exit
        title="Choose your team."
        link="Explore packages"
        href="/packages"
        art="case"
      />
    </Story>
  );
}
