/** @type {import('next').NextConfig} */
const nextConfig = {
  reactStrictMode: true,
  output: "standalone",
  // The Open Graph image routes read their fonts from disk; make sure the standalone build ships them.
  outputFileTracingIncludes: {
    "/opengraph-image": ["./assets/fonts/*"],
    "/blogs/[slug]/opengraph-image": ["./assets/fonts/*"],
  },
};
export default nextConfig;
