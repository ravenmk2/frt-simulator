import { defineConfig } from '@playwright/test'
export default defineConfig({
  workers: 1,
  timeout: 45000,
  expect: {timeout: 8000},
  use: {
    screenshot: 'only-on-failure',
    launchOptions: {executablePath: process.env.FRT_CHROMIUM || undefined},
    viewport: { width: 1440, height: 920 },
  },
})
