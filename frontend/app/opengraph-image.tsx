import { ImageResponse } from "next/og";
import { og, ogFonts } from "../lib/og";

export const alt = "Neeraj Singhi, Senior Go (Golang) Developer and Backend Lead";
export const size = { width: 1200, height: 630 };
export const contentType = "image/png";

export default async function OpenGraphImage() {
    return new ImageResponse(
        (
            <div
                style={{
                    background: og.bg,
                    backgroundImage: og.glow,
                    color: og.text,
                    display: "flex",
                    flexDirection: "column",
                    fontFamily: og.body,
                    height: "100%",
                    justifyContent: "space-between",
                    padding: "76px 84px 64px",
                    width: "100%",
                }}
            >
                <div style={{ display: "flex", flexDirection: "column" }}>
                    <div style={{ display: "flex", fontFamily: og.display, fontSize: 122, fontWeight: 700, letterSpacing: -3, lineHeight: 1 }}>
                        Neeraj Singhi
                    </div>
                    <div style={{ color: og.teal, display: "flex", fontSize: 42, marginTop: 30 }}>
                        Senior Golang developer &amp; backend lead.
                    </div>
                </div>
                <div style={{ alignItems: "flex-end", borderTop: `2px solid ${og.line}`, display: "flex", fontSize: 27, justifyContent: "space-between", paddingTop: 28, width: "100%" }}>
                    <div style={{ color: og.muted, display: "flex", flexDirection: "column", lineHeight: 1.4 }}>
                        <span>10+ years of Go, Node.js and TypeScript on AWS.</span>
                        <span>Now leading AI and RAG work.</span>
                    </div>
                    <div style={{ color: og.dim, display: "flex" }}>neerajsinghi.com</div>
                </div>
            </div>
        ),
        { ...size, fonts: await ogFonts() }
    );
}
