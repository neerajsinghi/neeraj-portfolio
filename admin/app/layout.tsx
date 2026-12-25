import type { Metadata } from "next";
import { Archivo, IBM_Plex_Mono, IBM_Plex_Sans } from "next/font/google";
import "./globals.css";

// Same families as the public site, so a title in the editor looks the way it will when published.
const sans = IBM_Plex_Sans({ subsets: ["latin"], weight: ["400", "500", "600"], variable: "--font-sans" });
const disp = Archivo({ subsets: ["latin"], axes: ["wdth"], variable: "--font-disp" });
const mono = IBM_Plex_Mono({ subsets: ["latin"], weight: ["400", "500", "600"], variable: "--font-mono" });

export const metadata: Metadata = {
    title: "Portfolio Editorial Console",
    description: "Private editorial administration for neerajsinghi.com",
    robots: { index: false, follow: false },
};

export default function RootLayout({ children }: { children: React.ReactNode }) {
    return <html lang="en" className={`${sans.variable} ${disp.variable} ${mono.variable}`}><body>{children}</body></html>;
}