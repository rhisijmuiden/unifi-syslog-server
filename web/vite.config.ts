// SPDX-License-Identifier: AGPL-3.0-or-later

import { writeFileSync } from 'node:fs'
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import legacy from '@vitejs/plugin-legacy'
import legacyCss from './scripts/legacy-css.mjs'

export default defineConfig({
  plugins: [
    react(),
    tailwindcss(),
    // Wall screens run old browser engines: Samsung MagicINFO players use the
    // Chromium of their Tizen version (Tizen 4 = Chromium 56 ... Tizen 8 =
    // Chromium 108). Engines older than Chrome 105 (no import.meta.resolve)
    // get a SystemJS bundle with polyfills; newer ones keep the modern chunks.
    legacy({
      targets: ['chrome >= 56', 'safari >= 11', 'firefox >= 60'],
      modernTargets: ['chrome >= 105', 'edge >= 105', 'safari >= 16.4', 'firefox >= 106'],
    }),
    // Tailwind 4 CSS needs Chrome 111+: old engines get a flattened copy.
    legacyCss(),
    // emptyOutDir removes the committed dist/.gitkeep, which go:embed needs
    // so that `go test ./...` works before the UI is built.
    { name: 'keep-gitkeep', closeBundle: () => writeFileSync('dist/.gitkeep', '') },
  ],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    chunkSizeWarningLimit: 1500,
    rolldownOptions: {
      output: {
        // Pages load lazily; keep shared icons and charts in a few vendor
        // chunks instead of dozens of tiny per-icon files.
        manualChunks(id: string) {
          if (id.includes('node_modules/lucide-react')) return 'icons'
          if (id.includes('node_modules/recharts') || id.includes('node_modules/d3-') || id.includes('node_modules/victory-vendor')) return 'charts'
          if (id.includes('node_modules/react') || id.includes('node_modules/scheduler')) return 'react'
        },
      },
    },
  },
  server: { port: 5173, proxy: { '/api': 'http://localhost:8080' } },
})
