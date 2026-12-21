import { Header } from "@/sections/overview/Header";
import { Hero } from "@/sections/overview/Hero";
import { Footer } from "@/sections/overview/Footer";
import { Servers } from "@/sections/servers";
import { Vpn } from "@/sections/vpn";
import { Network } from "@/sections/network";
import { Applications } from "@/sections/applications";
import { SelfHealing } from "@/sections/healing";
import { Operators } from "@/sections/operators";
import { Security } from "@/sections/security";
import "@/sections/overview/overview.css";

export default function Home() {
  return (
    <>
      <Header />
      <main>
        <Hero />
        <Servers />
        <Vpn />
        <Network />
        <Applications />
        <SelfHealing />
        <Operators />
        <Security />
      </main>
      <Footer />
    </>
  );
}
