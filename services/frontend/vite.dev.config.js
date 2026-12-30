import { readFileSync } from 'node:fs'
import { defineConfig, mergeConfig } from 'vite'
import base from './vite.config.js'

// Runs in the k3d cluster, see Dockerfile.dev, and does the job of the Gateway there:
// HTTPS and the routes of deploy/chart/templates/route.yaml.
export default mergeConfig(base, defineConfig({
  server: {
    host: true,
    port: 8443,
    strictPort: true,
    https: {
      cert: readFileSync('/certs/tls.crt'),
      key: readFileSync('/certs/tls.key'),
    },
    proxy: {
      '/api/': 'http://backend:8090',
      '/_/': 'http://backend:8090',
      '/relay/exec/': { target: 'http://relay-exec:8080', ws: true },
      '/relay/console/': { target: 'http://relay-exec:8080', ws: true },
      '/relay/ssh/': { target: 'http://relay-exec:8080', ws: true },
      '/relay/grade/': { target: 'http://relay-grader:8080', ws: true },
    },
  },
}))
