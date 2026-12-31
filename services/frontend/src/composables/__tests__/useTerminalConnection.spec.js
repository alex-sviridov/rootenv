import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { withSetup } from './utils'

const { mockToken, fit, proposeDimensions } = vi.hoisted(() => ({
  mockToken: 'test-token', fit: vi.fn(), proposeDimensions: vi.fn(),
}))

vi.mock('@/lib/pb', () => ({
  pb: { authStore: { get token() { return mockToken } } },
}))

vi.mock('@xterm/xterm', () => {
  class MockTerminal {
    constructor(options) {
      this.options = { ...options }
      this.cols = 80
      this.rows = 24
      this.buffer = []
      this.dataHandler = null
      this.resizeHandler = null
      this.selectionHandler = null
    }
    writeln(text) { this.buffer.push(text) }
    write(data) { this.buffer.push(data) }
    onData(handler) { this.dataHandler = handler }
    onResize(handler) { this.resizeHandler = handler }
    onSelectionChange(handler) { this.selectionHandler = handler }
    getSelection() { return '' }
    input(text) { this.buffer.push(text) }
    loadAddon() {}
    dispose() {}
    open() {}
    get textarea() { return { addEventListener: vi.fn() } }
  }
  return { Terminal: MockTerminal }
})

vi.mock('@xterm/addon-fit', () => {
  class MockFitAddon { fit = fit; proposeDimensions = proposeDimensions }
  return { FitAddon: MockFitAddon }
})

vi.mock('@xterm/addon-web-links', () => {
  class MockWebLinksAddon {}
  return { WebLinksAddon: MockWebLinksAddon }
})

import { useTerminalConnection } from '../useTerminalConnection'

class MockWebSocket {
  constructor(url) {
    this.url = url
    this.readyState = WebSocket.CONNECTING
    this.sent = []
    this.binaryType = null
    MockWebSocket.lastInstance = this
  }
  send(data) { this.sent.push(data) }
  close(code, reason) { this._closedWith = { code, reason } }
}
MockWebSocket.CONNECTING = 0
MockWebSocket.OPEN = 1
MockWebSocket.CLOSING = 2
MockWebSocket.CLOSED = 3

beforeEach(() => {
  fit.mockClear()
  MockWebSocket.lastInstance = null
  vi.stubGlobal('WebSocket', MockWebSocket)
  vi.stubGlobal('location', { protocol: 'http:', host: 'localhost:8080' })
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('useTerminalConnection', () => {
  it('opens WebSocket at /relay/exec/<attemptId>/<assetName>/ (ws for http)', async () => {
    const { unmount } = withSetup(() => useTerminalConnection('atm_123', 'workstation', 'exec'))
    await flushPromises()

    expect(MockWebSocket.lastInstance.url).toBe('ws://localhost:8080/relay/exec/atm_123/workstation/')
    unmount()
  })

  it('sets pb_auth cookie without Secure when protocol is http', async () => {
    let setCookieValue = null
    const originalDescriptor = Object.getOwnPropertyDescriptor(document, 'cookie')
    Object.defineProperty(document, 'cookie', {
      set(value) { setCookieValue = value },
      configurable: true,
    })

    try {
      const { unmount } = withSetup(() => useTerminalConnection('atm_123', 'workstation', 'exec'))
      await flushPromises()

      expect(setCookieValue).toContain('pb_auth=test-token')
      expect(setCookieValue).toContain('SameSite=Strict')
      expect(setCookieValue).toContain('path=/')
      expect(setCookieValue).not.toContain('Secure')
      unmount()
    } finally {
      if (originalDescriptor) Object.defineProperty(document, 'cookie', originalDescriptor)
    }
  })

  it('sets pb_auth cookie with Secure when protocol is https', async () => {
    vi.stubGlobal('location', { protocol: 'https:', host: 'example.com' })

    let setCookieValue = null
    const originalDescriptor = Object.getOwnPropertyDescriptor(document, 'cookie')
    Object.defineProperty(document, 'cookie', {
      set(value) { setCookieValue = value },
      configurable: true,
    })

    try {
      const { unmount } = withSetup(() => useTerminalConnection('atm_123', 'workstation', 'exec'))
      await flushPromises()

      expect(setCookieValue).toContain('pb_auth=test-token')
      expect(setCookieValue).toContain('SameSite=Strict')
      expect(setCookieValue).toContain('path=/')
      expect(setCookieValue).toContain('Secure')
      unmount()
    } finally {
      if (originalDescriptor) Object.defineProperty(document, 'cookie', originalDescriptor)
    }
  })

  it('opens WebSocket at wss when protocol is https', async () => {
    vi.stubGlobal('location', { protocol: 'https:', host: 'example.com' })

    const { unmount } = withSetup(() => useTerminalConnection('atm_123', 'workstation', 'exec'))
    await flushPromises()

    expect(MockWebSocket.lastInstance.url).toContain('wss://')
    unmount()
  })

  it('sets binaryType to arraybuffer', async () => {
    const { unmount } = withSetup(() => useTerminalConnection('atm_123', 'workstation', 'exec'))
    await flushPromises()

    expect(MockWebSocket.lastInstance.binaryType).toBe('arraybuffer')
    unmount()
  })

  it('sends nothing on open, so the token never reaches the shell', async () => {
    const { unmount } = withSetup(() => useTerminalConnection('atm_123', 'workstation', 'exec'))
    await flushPromises()

    MockWebSocket.lastInstance.onopen()

    expect(MockWebSocket.lastInstance.sent).toEqual([])
    unmount()
  })

  it('registers onData handler to forward terminal input to ws', async () => {
    const { result, unmount } = withSetup(() => useTerminalConnection('atm_123', 'workstation', 'exec'))
    await flushPromises()

    MockWebSocket.lastInstance.onopen()

    expect(result.terminal.dataHandler).not.toBeNull()
    unmount()
  })

  it('forwards terminal input through ws when onData fires', async () => {
    const { result, unmount } = withSetup(() => useTerminalConnection('atm_123', 'workstation', 'exec'))
    await flushPromises()

    MockWebSocket.lastInstance.readyState = MockWebSocket.OPEN
    MockWebSocket.lastInstance.onopen()
    result.terminal.dataHandler('ls')

    expect(MockWebSocket.lastInstance.sent).toContain('ls')
    unmount()
  })

  it('writes binary data from ws messages to terminal', async () => {
    const { result, unmount } = withSetup(() => useTerminalConnection('atm_123', 'workstation', 'exec'))
    await flushPromises()

    MockWebSocket.lastInstance.onmessage({ data: new ArrayBuffer(4) })

    expect(result.terminal.buffer.some(item => item instanceof Uint8Array)).toBe(true)
    unmount()
  })

  it('writes disconnect message on close with code and reason', async () => {
    const { result, unmount } = withSetup(() => useTerminalConnection('atm_123', 'workstation', 'exec'))
    await flushPromises()

    MockWebSocket.lastInstance.onclose({ code: 1008, reason: 'unauthorized' })

    const output = result.terminal.buffer.join('\n')
    expect(output).toContain('1008')
    expect(output).toContain('unauthorized')
    unmount()
  })

  it('writes disconnect message with code only when reason is empty', async () => {
    const { result, unmount } = withSetup(() => useTerminalConnection('atm_123', 'workstation', 'exec'))
    await flushPromises()

    MockWebSocket.lastInstance.onclose({ code: 1000, reason: '' })

    const output = result.terminal.buffer.join('\n')
    expect(output).toContain('1000')
    expect(output).not.toMatch(/1000.*:/)
    unmount()
  })

  it('explains that the lab is finished', async () => {
    const { result, unmount } = withSetup(() => useTerminalConnection('atm_123', 'workstation', 'exec'))
    await flushPromises()
    MockWebSocket.lastInstance.onclose({ code: 4001, reason: 'the lab is finished' })
    const output = result.terminal.buffer.join('')
    expect(output).toContain('The lab is finished')
    expect(output).not.toContain('Disconnected')
    unmount()
  })

  it('writes connection error on ws error', async () => {
    const { result, unmount } = withSetup(() => useTerminalConnection('atm_123', 'workstation', 'exec'))
    await flushPromises()

    MockWebSocket.lastInstance.onerror()

    expect(result.terminal.buffer.some(m => m.includes('Connection error'))).toBe(true)
    unmount()
  })

  it('closes ws with code 1000 on unmount when open', async () => {
    const { unmount } = withSetup(() => useTerminalConnection('atm_123', 'workstation', 'exec'))
    await flushPromises()

    MockWebSocket.lastInstance.readyState = MockWebSocket.OPEN
    unmount()

    expect(MockWebSocket.lastInstance._closedWith).toEqual({ code: 1000, reason: 'tab closed' })
  })

  it('does not close ws when already closing on unmount', async () => {
    const { unmount } = withSetup(() => useTerminalConnection('atm_123', 'workstation', 'exec'))
    await flushPromises()

    MockWebSocket.lastInstance.readyState = MockWebSocket.CLOSING
    unmount()

    expect(MockWebSocket.lastInstance._closedWith).toBeUndefined()
  })

  it('sends its size (0x01 + cols LE + rows LE) when connected and after every resize', async () => {
    const { result, unmount } = withSetup(() => useTerminalConnection('atm_123', 'workstation', 'exec'))
    await flushPromises()

    MockWebSocket.lastInstance.readyState = MockWebSocket.OPEN
    Object.assign(result.terminal, { cols: 80, rows: 24 })
    MockWebSocket.lastInstance.onopen()
    Object.assign(result.terminal, { cols: 300, rows: 50 })
    result.terminal.resizeHandler()

    const frames = MockWebSocket.lastInstance.sent.map(frame => [...new Uint8Array(frame)])
    expect(frames).toEqual([[1, 80, 0, 24, 0], [1, 44, 1, 50, 0]])
    unmount()
  })

  it('disposes terminal on unmount', async () => {
    const { result, unmount } = withSetup(() => useTerminalConnection('atm_123', 'workstation', 'exec'))
    await flushPromises()

    const spy = vi.spyOn(result.terminal, 'dispose')
    unmount()

    expect(spy).toHaveBeenCalled()
  })

  it('connects to the console of a virtual machine without resizing it', async () => {
    const { result, unmount } = withSetup(() => useTerminalConnection('atm_123', 'server-0', 'console'))
    await flushPromises()
    const ws = MockWebSocket.lastInstance
    expect(ws.url).toBe('ws://localhost:8080/relay/console/atm_123/server-0/')

    ws.onopen()
    result.fit()
    expect(fit).not.toHaveBeenCalled()

    ws.onclose({ code: 1000, reason: '' })
    expect(result.terminal.buffer.join('\n')).toContain('opened in another window')
    unmount()
  })

  it.each([
    ['fills the width', { cols: 120, rows: 60 }, 18],
    ['fits the height', { cols: 200, rows: 31 }, 14],
    ['stays readable in a narrow panel', { cols: 40, rows: 60 }, 10],
    ['does not become huge', { cols: 400, rows: 200 }, 20],
    ['is kept while the tab is hidden', { cols: NaN, rows: NaN }, 12],
  ])('the font of a console %s', async (_, dimensions, fontSize) => {
    const { result, unmount } = withSetup(() => useTerminalConnection('atm_123', 'server-0', 'console'))
    await flushPromises()
    proposeDimensions.mockReturnValue(dimensions)
    result.fit()
    expect(result.terminal.options.fontSize).toBe(fontSize)
    unmount()
  })
})
