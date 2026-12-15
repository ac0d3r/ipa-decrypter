import { reactive } from 'vue'
import { authApi } from './api'

// authState is the signed-in user, filled once by ensureAuth and kept in
// step by login, logout and 401 responses.
export const authState = reactive({
  checked: false,
  authed: false,
  isAdmin: false,
  username: '',
})

export function setUser(me) {
  Object.assign(authState, {
    checked: true,
    authed: true,
    isAdmin: !!me?.is_admin,
    username: me?.username || '',
  })
}

export function clearUser() {
  Object.assign(authState, { checked: true, authed: false, isAdmin: false, username: '' })
}

let pending = null

/** Resolves whether a user is signed in, asking the server only once. */
export async function ensureAuth() {
  if (!authState.checked) {
    pending ??= authApi
      .me()
      .then(setUser, clearUser)
      .finally(() => {
        pending = null
      })
    await pending
  }
  return authState.authed
}

export async function logout() {
  try {
    await authApi.logout()
  } catch {
    // The session is dropped locally either way.
  }
  clearUser()
}
