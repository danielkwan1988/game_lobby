import { api } from './api'

export interface AvatarOption { id: string; url: string }

export async function loadAvatars(): Promise<AvatarOption[]> {
  return (await api.get<{ avatars: AvatarOption[] }>('/api/avatars')).avatars
}
