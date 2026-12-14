import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';
import path from 'node:path';

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    dedupe: ['react', 'react-dom', 'lucide-react'],
  },
  server: {
    port: 5176,
    proxy: {
      '/api': 'http://127.0.0.1:8096',
      '/ws': {
        target: 'ws://127.0.0.1:8096',
        ws: true,
      },
      '/mcp': 'http://127.0.0.1:8096',
      '/healthz': 'http://127.0.0.1:8096',
      '/readyz': 'http://127.0.0.1:8096',
    },
  },
  build: {
    outDir: path.resolve(__dirname, '../cmd/taskgrid/webui/dist'),
    emptyOutDir: true,
    sourcemap: false,
    rollupOptions: {
      output: {
        manualChunks: {
          vendor: ['react', 'react-dom', 'react-router-dom', 'lucide-react'],
        },
      },
    },
  },
});
