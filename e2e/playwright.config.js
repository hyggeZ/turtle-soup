import { defineConfig } from '@playwright/test'

export default defineConfig({
  // Go skips directories beginning with "_". Playwright clears this directory
  // at startup, which otherwise races with "go test ./..." package discovery.
  outputDir: '_test-results',
  testMatch: ['journey.spec.js', 'room-offline.spec.js', 'accessibility.spec.js', 'trace-failure.spec.js', 'forum-retry.spec.js', 'lobby-timing.spec.js', 'home-layout.spec.js', 'plain-text.spec.js', 'creator.spec.js', 'playtest.spec.js'],
  workers: 1,
  retries: 0,
  reporter: [['list', { printSteps: true }]],
  use: {
    baseURL: 'http://127.0.0.1:4173',
    browserName: 'chromium',
    ...(process.env.E2E_BROWSER_CHANNEL ? { channel: process.env.E2E_BROWSER_CHANNEL } : {}),
    viewport: { width: 1440, height: 900 },
    trace: 'retain-on-failure',
  },
})
