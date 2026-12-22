import type { Metadata } from "next";
import { homepage, repository } from "@/lib/links";
import { Header } from "@/sections/overview/Header";
import { Hero } from "@/sections/overview/Hero";
import { Footer } from "@/sections/overview/Footer";
import { Servers } from "@/sections/servers";
import { Vpn } from "@/sections/vpn";
import { Network } from "@/sections/network";
import { Agent } from "@/sections/agent";
import { Applications } from "@/sections/applications";
import { SelfHealing } from "@/sections/healing";
import { Updates } from "@/sections/updates";
import { Security } from "@/sections/security";
import "@/sections/overview/overview.css";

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
    <>
      <Header />
      <main id="main">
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
        <Agent />
        <Applications />
        <SelfHealing />
        <Updates />
        <Security />
      </main>
      <Footer />
    </>
  );
}
