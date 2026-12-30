import PocketBase from 'pocketbase'

export const pb = new PocketBase(import.meta.env.VITE_API_URL)

// PocketBase answers 401 to an expired token, even to a request to sign in.
if (!pb.authStore.isValid) pb.authStore.clear()
