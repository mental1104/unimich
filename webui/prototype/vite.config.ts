import { svelte } from '@sveltejs/vite-plugin-svelte';
import type { UserConfig } from 'vite';

const config = (): UserConfig => ({
  base: '/lab/',
  plugins: [svelte({ configFile: false })],
  build: { outDir: process.env.LAB_OUT || 'dist', emptyOutDir: false },
});
export default config;
