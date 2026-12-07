import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createEmbedClient } from './embedClient'

const API_BASE = '/api/v1/embed/plaza'
const STORAGE_KEY = `embed_session:${API_BASE}`

let store: Map<string, string>
const fetchMock = vi.fn()

function installWindow() {
  store = new Map<string, string>()
  vi.stubGlobal('window', {
    sessionStorage: {
      getItem: (k: string) => store.get(k) ?? null,
      setItem: (k: string, v: string) => {
        store.set(k, String(v))
      },
      removeItem: (k: string) => {
        store.delete(k)
      }
    }
  })
  vi.stubGlobal('fetch', fetchMock)
}

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), { status })
}

function sessionOk(token = 'sess-1', expiresIn = 3600): Response {
  return jsonResponse(200, { code: 0, message: 'ok', data: { session_token: token, expires_in: expiresIn } })
}

function lastAuthHeader(): string | undefined {
  const init = fetchMock.mock.calls.at(-1)?.[1] as RequestInit | undefined
  return (init?.headers as Record<string, string> | undefined)?.Authorization
}

beforeEach(() => {
  fetchMock.mockReset()
  installWindow()
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('createEmbedClient 会话持久化', () => {
  it('刷新后 URL 无 token 时恢复本标签页会话', async () => {
    fetchMock.mockResolvedValueOnce(sessionOk())
    await createEmbedClient(API_BASE).createSession('sub2api-jwt', '42')
    expect(store.has(STORAGE_KEY)).toBe(true)

    // 模拟刷新：新的模块实例，内存会话为空
    const reloaded = createEmbedClient(API_BASE)
    await reloaded.createSession('', '42')
    fetchMock.mockResolvedValueOnce(jsonResponse(200, { code: 0, message: 'ok', data: [] }))
    await reloaded.request('/models')
    expect(lastAuthHeader()).toBe('Bearer sess-1')
  })

  it('既无 token 也无会话时报 missingParams', async () => {
    await expect(createEmbedClient(API_BASE).createSession('', '42')).rejects.toThrow('plaza.errors.missingParams')
  })

  it('user_id 与已存会话不一致时不复用', async () => {
    fetchMock.mockResolvedValueOnce(sessionOk())
    await createEmbedClient(API_BASE).createSession('sub2api-jwt', '42')
    await expect(createEmbedClient(API_BASE).createSession('', '99')).rejects.toThrow('plaza.errors.missingParams')
    expect(store.has(STORAGE_KEY)).toBe(false)
  })

  it('会话已过期时不恢复', async () => {
    fetchMock.mockResolvedValueOnce(sessionOk('sess-1', 10))
    await createEmbedClient(API_BASE).createSession('sub2api-jwt', '42')
    await expect(createEmbedClient(API_BASE).createSession('', '42')).rejects.toThrow('plaza.errors.missingParams')
  })

  it('后端 401 时清掉已存会话', async () => {
    fetchMock.mockResolvedValueOnce(sessionOk())
    const client = createEmbedClient(API_BASE)
    await client.createSession('sub2api-jwt', '42')
    fetchMock.mockResolvedValueOnce(jsonResponse(401, { code: 401, message: 'plaza.errors.sessionExpired' }))
    await expect(client.request('/models')).rejects.toThrow('plaza.errors.sessionExpired')
    expect(store.has(STORAGE_KEY)).toBe(false)
  })

  it('不同嵌入页的会话互相隔离', async () => {
    fetchMock.mockResolvedValueOnce(sessionOk())
    await createEmbedClient(API_BASE).createSession('sub2api-jwt', '42')
    await expect(createEmbedClient('/api/v1/embed/kyc').createSession('', '42')).rejects.toThrow(
      'plaza.errors.missingParams'
    )
  })
})
