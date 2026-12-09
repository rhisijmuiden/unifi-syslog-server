// SPDX-License-Identifier: AGPL-3.0-or-later

import { writeFileSync } from 'node:fs'
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

export default defineConfig({
  plugins: [
    react(),
    tailwindcss(),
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
