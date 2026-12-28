import type { AccessToken, CreatedAccessToken } from '../../../client'

export interface NewAccessToken {
  name: string
  scope: 'read' | 'write'
  expires_at?: string
}

// TokenSource is what the access token list works on: the store of the
// profile and the one of a service account both provide it.
export interface TokenSource {
  items: AccessToken[]
  isLoading: boolean
  error: boolean
  load: () => Promise<void>
  create: (input: NewAccessToken) => Promise<CreatedAccessToken | null>
  revoke: (id: string) => Promise<boolean>
}
