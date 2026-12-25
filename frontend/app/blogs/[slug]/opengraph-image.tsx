import { ImageResponse } from "next/og";
import { getBlogPost } from "../../../lib/blogs";
import { og, ogFonts } from "../../../lib/og";

export const alt = "Engineering article by Neeraj Singhi";
export const size = { width: 1200, height: 630 };
export const contentType = "image/png";

type Props = { params: Promise<{ slug: string }> };

export default async function BlogOpenGraphImage({ params }: Props) {
    const { slug } = await params;
    let title = "Engineering notes";
    let tags: string[] = [];
    try {
        const post = await getBlogPost(slug);
        if (post) {
            title = post.title;
            tags = post.tags.slice(0, 4);
        }
    } catch {
        // Fall back to the generic card if the blog API is unavailable.
    }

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
                    padding: "64px 84px",
                    width: "100%",
                }}
            >
                <div style={{ alignItems: "baseline", display: "flex", fontSize: 27, justifyContent: "space-between", width: "100%" }}>
                    <div style={{ display: "flex", fontFamily: og.display, fontSize: 30, fontWeight: 700 }}>Neeraj Singhi</div>
                    <div style={{ color: og.dim, display: "flex" }}>neerajsinghi.com/blogs</div>
                </div>
                <div style={{ display: "flex", fontFamily: og.display, fontSize: title.length > 90 ? 46 : title.length > 55 ? 56 : 66, fontWeight: 700, letterSpacing: -1.5, lineHeight: 1.12 }}>
                    {title}
                </div>
                <div style={{ borderTop: `2px solid ${og.line}`, color: og.muted, display: "flex", fontSize: 27, paddingTop: 26, width: "100%" }}>
                    {tags.length ? tags.join(", ") : "Go, distributed backends, cloud infrastructure and applied AI"}
                </div>
            </div>
        ),
        { ...size, fonts: await ogFonts() }
    );
}
