import { execSync } from "node:child_process";
import { fileURLToPath } from "node:url";

// Static export: `NEXT_EXPORT=1 next build` produces a pure static directory to web/out, which can be directly thrown into
// Run nginx web root directory. Development (next dev) does not set this variable, and retains /api reverse generation and hot update.
const isExport = process.env.NEXT_EXPORT === "1";
// Vercel demo: The entire site is mocked, no backend, no need for /api reverse generation.
const isMock = process.env.NEXT_PUBLIC_MOCK === "1";

function gitCommitBuildId() {
  try {
    return execSync("git rev-parse --short HEAD", {
      cwd: fileURLToPath(new URL("..", import.meta.url)),
      encoding: "utf8",
      stdio: ["ignore", "pipe", "ignore"],
    }).trim();
  } catch {
    return "artex";
  }
}

// BUILD_ID will be used as the directory name of .next/static/<id>/ and written into the product URL: only letters, numbers,
// Dots, underscores and hyphens must start with letters or numbers to avoid "/", "..", spaces, etc. from generating illegal directories.
const buildIdPattern = /^[A-Za-z0-9][A-Za-z0-9._-]*$/;

function resolveBuildId() {
  const override = process.env.ARTEX_BUILD_ID;
  if (!override) return gitCommitBuildId();
  if (!buildIdPattern.test(override)) {
    throw new Error(
      `ARTEX_BUILD_ID can only contain letters, numbers, dots, underscores, and hyphens, and must start with a letter or number: ${JSON.stringify(override)}`,
    );
  }
  return override;
}

/** @type {import('next').NextConfig} */
const nextConfig = {
  // Avoid the lockfile of the parent directory from affecting root directory inference and resource path generation.
  turbopack: { root: fileURLToPath(new URL(".", import.meta.url)) },
  reactCompiler: true,
  // Reproducible build: Next Each build will randomly generate BUILD_ID and write it into index.html and RSC payload, etc.
  // 300+ products, resulting in different binaries obtained by building the same source code twice. By default, the short hash of the current submission is taken:
  // Repeated builds of the same submission will still be consistent byte by byte, and different submissions will not share the same product directory. Available ARTEX_BUILD_ID
  // Explicit override (letters, numbers, dots, underscores, and hyphens only); source packages without .git fallback to "artex".
  generateBuildId: async () => resolveBuildId(),
  // Allow access to dev resources (HMR) from LAN IP, add and delete as needed.
  // During the dev stage, any IPv4 source is allowed to access /_next/* and HMR (LAN IP changes are not affected).
  // Note: Next prohibits naked "*" for security reasons and requires segmented wildcarding; "*.*.*.*" matches any IPv4.
  allowedDevOrigins: ["*.*.*.*"],
  compiler: {
    removeConsole: process.env.NODE_ENV === "production",
  },
  ...(isExport
    ? {
        // Pure static export: no Node runtime; images are not optimized; each route outputs <route>/index.html.
        output: "export",
        images: { unoptimized: true },
        trailingSlash: true,
      }
    : isMock
      ? {
          // Vercel mock demo: no backend, no need for /api backend.
          images: { unoptimized: true },
        }
      : {
          // Development: Reverse /api/* to Go backend (default: 8787, can be overridden with AUTOPENTEST_API).
          async rewrites() {
            const backend = process.env.AUTOPENTEST_API ?? "http://localhost:8787";
            return [{ source: "/api/:path*", destination: `${backend}/api/:path*` }];
          },
        }),
};

export default nextConfig;
