import { Vpn } from "@/sections/vpn";
import { Updates } from "@/sections/story/Updates";
import { Story, Feature, Gallery, Art, Exit } from "@/sections/story";
import type { Metadata } from "next";
import { homepage, repository } from "@/lib/links";
import { Hero } from "@/sections/overview/Hero";
import { Servers } from "@/sections/servers";
import { Network } from "@/sections/network";
import { SelfHealing } from "@/sections/healing";

const title = "Chomage — Manage your self-hosted servers and apps with Git";
const description =
  "Connect home and rented servers over WireGuard, run Kubernetes apps and manage updates from one Git repository with Chomage.";
const image = {
  url: new URL("images/social/chomage.png", homepage).href,
  width: 1200,
  height: 630,
  alt: "Chomage — Your stack, in sync. A three-layer model of apps, a router and a server.",
};

export const metadata: Metadata = {
  title,
  description,
  alternates: { canonical: homepage },
  openGraph: {
    type: "website",
    siteName: "Chomage",
    url: homepage,
    title,
    description,
    images: [image],
  },
  twitter: {
    card: "summary_large_image",
    title,
    description,
    images: [image],
  },
};

const software = {
  "@context": "https://schema.org",
  "@type": "SoftwareApplication",
  name: "Chomage",
  applicationCategory: "DeveloperApplication",
  operatingSystem: "Linux",
  url: homepage,
  sameAs: repository,
  image: image.url,
  description,
};

export default function Home() {
  return (
    <Story>
      <script
        type="application/ld+json"
        dangerouslySetInnerHTML={{
          __html: JSON.stringify(software).replace(/</g, "\\u003c"),
        }}
      />
      <Hero />
      <Servers />
      <Vpn />
      <Network />
      <Gallery
        id="apps"
        number="04"
        label="Applications"
        title="Make room for your favorites."
        variant="pastimes"
        items={[
          ["camera", "Your photos", "Share an album with family."],
          ["tape", "Your music", "Take your collection anywhere."],
          ["web", "Your website", "Open it up to the world."],
        ]}
      />
      <Feature
        id="operators"
        number="05"
        label="Configuration"
        title="One plan. Every change."
        text="Keep your setup in a private Git repository and see how it evolved."
        scene="timeline"
      >
        <Art name="history" />
        <ol>
          <li>Added home server</li>
          <li>Connected Paris</li>
          <li>Published website</li>
        </ol>
      </Feature>
      <SelfHealing />
      <Updates />
      <Feature
        id="security"
        number="08"
        label="Security"
        title="You hold the keys."
        text="You approve new servers and decide who gets access."
        reverse
        scene="safe"
        tone="cream"
      >
        <Art name="vault" />
        <span className="pin">Private</span>
      </Feature>
      <Exit
        href="/principles"
        title="What keeps it all in sync?"
        link="Explore the principles"
        art="focus"
      />
    </Story>
  );
}
