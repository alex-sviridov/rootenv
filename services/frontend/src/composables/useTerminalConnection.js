import { onMounted, onUnmounted } from 'vue'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import { WebLinksAddon } from '@xterm/addon-web-links'
import '@xterm/xterm/css/xterm.css'
import { openRelay } from '@/lib/relay'

const SCROLLBACK_LINES = 10000
const FONT_SIZE = 12
const CONSOLE_FONT_SIZE = { min: 10, max: 20 }
const CLOSE_FINISHED = 4001 // sent by relay-exec
const CONSOLE_NOTE_ROWS = 3 // room for the note below the console, see TerminalPanel.vue

// `protocol` is "exec", a shell in a container, "ssh", a shell in a virtual machine, or
// "console", its serial console. A serial console cannot be told the window size, so the terminal keeps
// xterm's default of 80x24, which is also what programs in the machine assume, and the font
// grows or shrinks to fill the panel instead.
export function useTerminalConnection(attemptId, assetName, protocol) {
  const isConsole = protocol === 'console'
  const terminal = new Terminal({
    scrollback: SCROLLBACK_LINES,
    cursorBlink: true,
    cursorStyle: 'block',
    fontFamily: 'monospace',
    fontSize: FONT_SIZE,
    theme: {
      background: '#0f172a',
      foreground: '#cbd5e1',
      cursor: '#cbd5e1',
    },
  })

  const fitAddon = new FitAddon()
  terminal.loadAddon(fitAddon)
  terminal.loadAddon(new WebLinksAddon())

  let ws = null
  let isUnmounting = false

  function fitFont() {
    const size = fitAddon.proposeDimensions() // what would fit with the current font
    if (!size?.cols || !size.rows) return // the tab is hidden
    const scale = Math.min(size.cols / terminal.cols, (size.rows - CONSOLE_NOTE_ROWS) / terminal.rows)
    const fontSize = Math.floor(terminal.options.fontSize * scale)
    terminal.options.fontSize = Math.min(Math.max(fontSize, CONSOLE_FONT_SIZE.min), CONSOLE_FONT_SIZE.max)
  }

  const fit = () => {
    if (isConsole) fitFont()
    else fitAddon.fit()
  }

  function sendSize() {
    if (ws.readyState !== WebSocket.OPEN) return
    const buf = new ArrayBuffer(5)
    const view = new DataView(buf)
    view.setUint8(0, 0x01)
    view.setUint16(1, terminal.cols, true)
    view.setUint16(3, terminal.rows, true)
    ws.send(buf)
  }

  function connect() {
    ws = openRelay(`${protocol}/${attemptId}/${assetName}`)
    ws.binaryType = 'arraybuffer'

    ws.onopen = () => {
      terminal.onData((data) => {
        if (ws && ws.readyState === WebSocket.OPEN) {
          ws.send(data)
        }
      })

      fit()
      sendSize() // the terminal usually has its size before the connection is open
      terminal.onResize(sendSize)
      window.addEventListener('resize', fit)
    }

    ws.onmessage = (e) => {
      terminal.write(new Uint8Array(e.data))
    }

    ws.onclose = (e) => {
      if (isUnmounting) return
      if (e.code === CLOSE_FINISHED) {
        terminal.writeln('\r\nThe lab is finished, its terminals are closed.')
        return
      }
      if (isConsole && e.code === 1000) {
        terminal.writeln('\r\nThe console was closed: the server stopped, or its console was opened in another window.')
        return
      }
      const reason = e.reason ? `: ${e.reason}` : ''
      terminal.writeln(`\r\nDisconnected (code ${e.code}${reason})`)
    }

    ws.onerror = () => {
      terminal.writeln('\r\nConnection error')
    }
  }

  onMounted(() => {
    terminal.writeln('Connecting…')
    connect()
  })

  onUnmounted(() => {
    isUnmounting = true
    if (ws) {
      if (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING) {
        ws.close(1000, 'tab closed')
      }
    }
    window.removeEventListener('resize', fit)
    terminal.dispose()
  })

  return { terminal, fit }
}
