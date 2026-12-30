import { pb } from '@/lib/pb'

const COOKIE_SCOPE = 'SameSite=Strict; path=/relay/'

// A browser cannot send headers with a WebSocket, so the token goes in a cookie.
export function openRelay(path) {
  const isSecure = location.protocol === 'https:'
  document.cookie = `pb_auth=${pb.authStore.token}; ${COOKIE_SCOPE}${isSecure ? '; Secure' : ''}`
  return new WebSocket(`${isSecure ? 'wss' : 'ws'}://${location.host}/relay/${path}/`)
}

export function forgetRelayToken() {
  document.cookie = `pb_auth=; max-age=0; ${COOKIE_SCOPE}`
}
