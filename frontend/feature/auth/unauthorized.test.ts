import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { client } from '../../client/client.gen'
import { handleUnauthorized } from './unauthorized'

type Store = Parameters<typeof handleUnauthorized>[0]

const fetchMock = vi.fn()

function makeStore(token = 'old') {
  const store = {
    isAuthenticated: true,
    tokens: { idToken: token } as { idToken: string } | undefined,
    refresh: vi.fn(async () => {
      store.tokens = { idToken: 'new' }

      return true
    }),
    expireSession: vi.fn(async () => undefined),
  }

  return store
}

function bearer(call: unknown[]): string | null {
  return (call[0] as Request).headers.get('Authorization')
}

describe('handleUnauthorized', () => {
  let ids: ReturnType<typeof handleUnauthorized>

  beforeEach(() => {
    fetchMock.mockReset()
    client.setConfig({
      baseUrl: 'http://api.test',
      fetch: fetchMock,
      throwOnError: false,
    })
  })

  afterEach(() => {
    client.interceptors.request.eject(ids.request)
    client.interceptors.response.eject(ids.response)
  })

  function setup(store = makeStore()) {
    ids = handleUnauthorized(store as unknown as Store)

    return store
  }

  function call() {
    return client.post({
      url: '/things',
      body: { name: 'x' },
      headers: { Authorization: 'Bearer old' },
    })
  }

  it('renews the tokens and repeats the request once', async () => {
    const store = setup()

    fetchMock
      .mockResolvedValueOnce(new Response('{}', { status: 401 }))
      .mockResolvedValueOnce(
        new Response('{"ok":true}', {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        })
      )

    const result = await call()

    expect(store.refresh).toHaveBeenCalledTimes(1)
    expect(store.expireSession).not.toHaveBeenCalled()
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(bearer(fetchMock.mock.calls[1])).toBe('Bearer new')
    expect(await (fetchMock.mock.calls[1][0] as Request).text()).toBe(
      '{"name":"x"}'
    )
    expect(result.data).toEqual({ ok: true })
  })

  it('ends the session when the renewal fails', async () => {
    const store = setup()

    store.refresh.mockResolvedValue(false)
    fetchMock.mockResolvedValueOnce(new Response('{}', { status: 401 }))

    const result = await call()

    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(result.response?.status).toBe(401)
  })

  it('shares one renewal between concurrent requests', async () => {
    const store = setup()

    fetchMock.mockImplementation(async (req: Request) =>
      req.headers.get('Authorization') === 'Bearer new'
        ? new Response('{}', { status: 200 })
        : new Response('{}', { status: 401 })
    )

    const results = await Promise.all([call(), call(), call()])

    expect(store.refresh).toHaveBeenCalledTimes(1)
    expect(results.map((r) => r.response?.status)).toEqual([200, 200, 200])
  })

  it('ends the session when the repeated request is refused too', async () => {
    const store = setup()

    fetchMock.mockResolvedValue(new Response('{}', { status: 401 }))

    const result = await call()

    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(store.refresh).toHaveBeenCalledTimes(1)
    expect(store.expireSession).toHaveBeenCalledTimes(1)
    expect(result.response?.status).toBe(401)
  })

  it('leaves other answers alone', async () => {
    const store = setup()

    fetchMock.mockResolvedValue(new Response('{}', { status: 403 }))

    const result = await call()

    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(store.refresh).not.toHaveBeenCalled()
    expect(result.response?.status).toBe(403)
  })

  it('leaves a 401 alone while nobody is signed in', async () => {
    const store = makeStore()

    store.isAuthenticated = false
    setup(store)
    fetchMock.mockResolvedValue(new Response('{}', { status: 401 }))

    const result = await call()

    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(store.refresh).not.toHaveBeenCalled()
    expect(result.response?.status).toBe(401)
  })
})
