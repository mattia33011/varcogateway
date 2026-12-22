// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { cn } from "cn";

// The "open V" of the design: two bars that do not touch at the bottom (the
// gap) and a dot that enters. The left bar takes the color of the text, the
// right bar and the dot the accent: the SVG reads the colors of the theme.
function MarkShapes() {
  return (
    <>
      <path d="M5 8h14l10 48h-9Z" className="fill-foreground" />
      <path d="M59 8H45L35 56h9Z" className="fill-primary" />
      <circle cx="32" cy="20" r="5" className="fill-primary" />
    </>
  );
}

// "varco" in Space Grotesk Bold at 48 units, tracking -0.04em, converted to
// outlines from the font file of @fontsource/space-grotesk (OFL), so that the
// logo does not wait for a font to load.
const wordmark =
  "M93.95 49L84.35 49L76.77 25.19L83.2 25.19L88.72 44.58L89.58 44.58L95.1 25.19L101.54 25.19M110.48 49.67Q107.94 49.67 105.92 48.78Q103.9 47.9 102.73 46.19Q101.55 44.49 101.55 42.04Q101.55 39.59 102.73 37.94Q103.9 36.28 105.99 35.44Q108.08 34.6 110.77 34.6L117.3 34.6L117.3 33.26Q117.3 31.58 116.24 30.5Q115.18 29.42 112.88 29.42Q110.62 29.42 109.52 30.45Q108.42 31.48 108.08 33.11L102.51 31.24Q103.09 29.42 104.36 27.9Q105.63 26.39 107.77 25.46Q109.9 24.52 112.98 24.52Q117.68 24.52 120.42 26.87Q123.15 29.22 123.15 33.69L123.15 42.57Q123.15 44.01 124.5 44.01L126.42 44.01L126.42 49L122.38 49Q120.61 49 119.46 48.14Q118.3 47.27 118.3 45.83L118.3 45.78L117.39 45.78Q117.2 46.36 116.53 47.3Q115.86 48.23 114.42 48.95Q112.98 49.67 110.48 49.67M111.54 44.78Q114.08 44.78 115.69 43.36Q117.3 41.94 117.3 39.59L117.3 39.11L111.2 39.11Q109.52 39.11 108.56 39.83Q107.6 40.55 107.6 41.85Q107.6 43.14 108.61 43.96Q109.62 44.78 111.54 44.78M134.88 49L128.83 49L128.83 25.19L134.78 25.19L134.78 27.88L135.65 27.88Q136.18 26.44 137.4 25.77Q138.62 25.1 140.26 25.1L143.14 25.1L143.14 30.47L140.16 30.47Q137.86 30.47 136.37 31.7Q134.88 32.92 134.88 35.46M156.16 49.67Q152.7 49.67 149.9 48.23Q147.09 46.79 145.46 44.06Q143.82 41.32 143.82 37.43L143.82 36.76Q143.82 32.87 145.46 30.14Q147.09 27.4 149.9 25.96Q152.7 24.52 156.16 24.52Q159.57 24.52 162.02 25.72Q164.46 26.92 165.98 29.01Q167.49 31.1 167.97 33.74L162.11 34.98Q161.92 33.54 161.25 32.39Q160.58 31.24 159.35 30.57Q158.13 29.9 156.3 29.9Q154.48 29.9 153.02 30.69Q151.55 31.48 150.71 33.04Q149.87 34.6 149.87 36.86L149.87 37.34Q149.87 39.59 150.71 41.15Q151.55 42.71 153.02 43.5Q154.48 44.3 156.3 44.3Q159.04 44.3 160.46 42.88Q161.87 41.46 162.26 39.16L168.11 40.55Q167.49 43.1 165.98 45.18Q164.46 47.27 162.02 48.47Q159.57 49.67 156.16 49.67M182.43 49.67Q178.88 49.67 176.05 48.23Q173.22 46.79 171.58 44.06Q169.95 41.32 169.95 37.48L169.95 36.71Q169.95 32.87 171.58 30.14Q173.22 27.4 176.05 25.96Q178.88 24.52 182.43 24.52Q185.98 24.52 188.82 25.96Q191.65 27.4 193.28 30.14Q194.91 32.87 194.91 36.71L194.91 37.48Q194.91 41.32 193.28 44.06Q191.65 46.79 188.82 48.23Q185.98 49.67 182.43 49.67M182.43 44.3Q185.22 44.3 187.04 42.5Q188.86 40.7 188.86 37.34L188.86 36.86Q188.86 33.5 187.06 31.7Q185.26 29.9 182.43 29.9Q179.65 29.9 177.82 31.7Q176 33.5 176 36.86L176 37.34Q176 40.7 177.82 42.5Q179.65 44.3 182.43 44.3";

/**
 * The mark and the name of the panel. The logo is one image named "Varco";
 * where the name is written next to it, use decorative.
 */
export function Brand({
  mark = false,
  decorative = false,
  className,
}: {
  /** Only the mark, without the name. */
  mark?: boolean;
  /** The name is already in the text around it: hide the logo from assistive technology. */
  decorative?: boolean;
  className?: string;
}) {
  return (
    <svg
      viewBox={mark ? "0 0 64 64" : "0 0 200 64"}
      xmlns="http://www.w3.org/2000/svg"
      className={cn(mark ? "h-7 w-7" : "h-7 w-auto", className)}
      {...(decorative
        ? { "aria-hidden": true }
        : { role: "img", "aria-label": "Varco" })}
    >
      <MarkShapes />
      {!mark && <path d={wordmark} className="fill-foreground" />}
    </svg>
  );
}
