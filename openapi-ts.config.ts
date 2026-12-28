import { defineConfig } from '@hey-api/openapi-ts'

export default defineConfig({
  input: './openapi/v1.yaml',
  output: 'frontend/client',
})
