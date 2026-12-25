import { readFile } from "node:fs/promises";
import { join } from "node:path";

// Colours and type for the Open Graph images, kept in step with app/globals.css.
export const og = {
    bg: "#0B0F1A",
    text: "#E8EDF9",
    muted: "#9AA5BF",
    dim: "#7682A0",
    teal: "#4FD1C5",
    line: "rgba(150, 170, 215, .22)",
    glow: "radial-gradient(900px 520px at 88% -12%, rgba(79, 209, 197, .16), rgba(79, 209, 197, 0) 62%)",
    display: "Archivo Expanded",
    body: "IBM Plex Sans",
};

// ImageResponse cannot use the variable fonts next/font loads for the pages,
// so the two static cuts it needs live in assets/fonts (both under the SIL Open Font License).
export async function ogFonts() {
    const dir = join(process.cwd(), "assets", "fonts");
    const [display, body] = await Promise.all([
        readFile(join(dir, "Archivo-Expanded-Bold.ttf")),
        readFile(join(dir, "IBMPlexSans-Regular.ttf")),
    ]);
    return [
        { name: og.display, data: display, weight: 700 as const, style: "normal" as const },
        { name: og.body, data: body, weight: 400 as const, style: "normal" as const },
    ];
}
