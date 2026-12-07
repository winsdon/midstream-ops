/**
 * sub2api iframe 嵌入页通用 API 客户端。
 *
 * 刻意不复用 api/client.ts：那个 axios 实例会无条件注入 monitor 管理员 token，
 * 并在 401 时清空 token + 跳转登录页——嵌入页是另一套身份体系（sub2api 用户），
 * 两者混用会互相破坏登录态。
 *
 * 会话 token 存模块级变量，并镜像到 sessionStorage（按 apiBase 分键）：
 * 嵌入页拿到 sub2api token 后会立刻从地址栏抹掉，若会话只在内存里，
 * 用户一刷新 iframe 就既没 URL token 也没会话，只能报「缺少参数」。
 * 选 sessionStorage 而非 localStorage：只活在当前标签页，关掉即失效，
 * 也不会与后台管理员登录态（localStorage）混淆。存的是本站短期会话，
 * 不是 sub2api 的原始 JWT。
 * 也刻意不用 Cookie：嵌入页的 CSRF 安全性完全依赖「凭据只在 Authorization 头里」
 * 这一前提，一旦引入 Cookie，跨站表单提交就能带上凭据。
 *
 * 每个嵌入页各自 createEmbedClient 一次，会话互相隔离 —— 广场页的会话过期
 * 不该把 KYC 页一起顶掉。
 */

interface Envelope<T> {
  code: number
  message: string
  data: T
}

export interface EmbedClient {
  /**
   * 用 sub2api 透传的 token 换取本站短期会话。userId 仅供后端比对，不作为身份依据。
   *
   * sub2apiToken 为空（页面刷新后 URL 里的 token 已被抹掉）时，改为恢复本标签页
   * 之前换到的、未过期且 user_id 一致的会话；没有可恢复的会话才抛 missingParams。
   */
  createSession(sub2apiToken: string, userId: string): Promise<void>
  request<T>(path: string, options?: RequestInit): Promise<T>
  /**
   * 带会话凭据取二进制产物，返回可直接喂给 <img>/<video> 的 object URL。
   *
   * 【为什么不能直接把 URL 写进 src】产物端点需要 Authorization 头，
   * 而 <img src>/<video src> 发的是不带自定义头的裸请求，必然 401。
   * 由 fetch 取回 blob 再转 object URL 是唯一可行路径。
   *
   * 调用方必须在元素销毁时 URL.revokeObjectURL，否则 blob 会一直占内存。
   */
  fetchObjectURL(path: string): Promise<string>
}

/**
 * 创建一个绑定到指定 API 前缀的嵌入客户端。
 * @param apiBase 形如 `/api/v1/embed/plaza`
 */
interface StoredSession {
  token: string
  userId: string
  /** 毫秒时间戳 */
  expiresAt: number
}

/** 过期判定的安全余量：剩余不足这么久就视为过期，不恢复一个马上失效的会话。 */
const EXPIRY_MARGIN_MS = 30_000

/**
 * sessionStorage 在部分浏览器的第三方 iframe / 隐私模式下访问会直接抛异常，
 * 因此读写都兜底：存不了只是退化成「刷新需重新进入」，不能让页面崩掉。
 */
function readStored(key: string): StoredSession | null {
  try {
    const raw = window.sessionStorage.getItem(key)
    if (!raw) return null
    const parsed = JSON.parse(raw) as Partial<StoredSession>
    if (typeof parsed.token !== 'string' || typeof parsed.expiresAt !== 'number') return null
    return { token: parsed.token, userId: parsed.userId ?? '', expiresAt: parsed.expiresAt }
  } catch {
    return null
  }
}

function writeStored(key: string, value: StoredSession | null): void {
  try {
    if (value) window.sessionStorage.setItem(key, JSON.stringify(value))
    else window.sessionStorage.removeItem(key)
  } catch {
    // 存储不可用：静默降级，见 readStored 注释
  }
}

export function createEmbedClient(apiBase: string): EmbedClient {
  const storageKey = `embed_session:${apiBase}`
  let sessionToken: string | null = null

  /** 组装请求头：会话凭据 + 按需的 Content-Type。 */
  function buildHeaders(options: RequestInit): HeadersInit {
    const headers: Record<string, string> = { Accept: 'application/json' }
    // FormData 必须由浏览器自行设置 Content-Type（要带 multipart boundary），
    // 手动指定会让后端解析失败。
    if (!(options.body instanceof FormData)) {
      headers['Content-Type'] = 'application/json'
    }
    if (sessionToken) headers.Authorization = `Bearer ${sessionToken}`
    return { ...headers, ...((options.headers as Record<string, string>) ?? {}) }
  }

  /**
   * 发起请求并解包后端 envelope。
   * 错误信息是 i18n key（后端约定），调用方直接 t(key) 渲染。
   */
  async function request<T>(path: string, options: RequestInit = {}): Promise<T> {
    let resp: Response
    try {
      resp = await fetch(`${apiBase}${path}`, {
        ...options,
        headers: buildHeaders(options)
      })
    } catch {
      throw new Error('plaza.errors.network')
    }

    const text = await resp.text()
    let body: Partial<Envelope<T>>
    try {
      body = text ? JSON.parse(text) : {}
    } catch {
      throw new Error('plaza.errors.loadFailed')
    }

    if (resp.status === 401) dropSession()
    if (!resp.ok || body.code !== 0) {
      throw new Error(body.message || 'plaza.errors.loadFailed')
    }
    return body.data as T
  }

  async function fetchObjectURL(path: string): Promise<string> {
    let resp: Response
    try {
      resp = await fetch(`${apiBase}${path}`, {
        headers: sessionToken ? { Authorization: `Bearer ${sessionToken}` } : {}
      })
    } catch {
      throw new Error('plaza.errors.network')
    }
    if (resp.status === 401) dropSession()
    if (!resp.ok) {
      // 失败响应是 JSON envelope，错误信息即 i18n key
      try {
        const body = (await resp.json()) as Partial<Envelope<unknown>>
        throw new Error(body.message || 'plaza.errors.loadFailed')
      } catch (e) {
        throw e instanceof Error ? e : new Error('plaza.errors.loadFailed')
      }
    }
    return URL.createObjectURL(await resp.blob())
  }

  /** 会话被后端拒绝（过期 / 服务重启丢失）时清掉，下次刷新不再拿死会话去撞。 */
  function dropSession(): void {
    sessionToken = null
    writeStored(storageKey, null)
  }

  /** 恢复本标签页的已有会话；user_id 与 URL 不一致视为换了人，不复用。 */
  function restoreSession(userId: string): boolean {
    const stored = readStored(storageKey)
    if (!stored) return false
    const expired = stored.expiresAt - EXPIRY_MARGIN_MS <= Date.now()
    if (expired || (userId !== '' && stored.userId !== userId)) {
      writeStored(storageKey, null)
      return false
    }
    sessionToken = stored.token
    return true
  }

  async function createSession(sub2apiToken: string, userId: string): Promise<void> {
    if (!sub2apiToken) {
      if (restoreSession(userId)) return
      throw new Error('plaza.errors.missingParams')
    }
    const data = await request<{ session_token: string; expires_in: number }>('/session', {
      method: 'POST',
      body: JSON.stringify({ sub2api_token: sub2apiToken, user_id: userId })
    })
    sessionToken = data.session_token
    writeStored(storageKey, {
      token: data.session_token,
      userId,
      expiresAt: Date.now() + data.expires_in * 1000
    })
  }

  return { createSession, request, fetchObjectURL }
}
