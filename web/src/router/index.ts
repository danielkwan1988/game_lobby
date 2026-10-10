import { createRouter, createWebHistory } from 'vue-router'
import { useAuthStore } from '../stores/auth'

const routes = [
  { path: '/friends', name: 'friends', component: () => import('../views/FriendsView.vue'), meta: { requiresAccount: true } },
  { path: '/', name: 'lobby', component: () => import('../views/LobbyView.vue') },
  { path: '/games/:gameId', name: 'game', component: () => import('../views/GameView.vue') },
  { path: '/rooms/:roomId', name: 'room', component: () => import('../views/RoomView.vue') },
  { path: '/sign-in', name: 'sign-in', component: () => import('../views/SignInView.vue') },
  { path: '/sign-up', name: 'sign-up', component: () => import('../views/SignUpView.vue') },
  { path: '/guide', name: 'guide', component: () => import('../views/GuideView.vue') },
  {
    path: '/mine',
    name: 'mine',
    component: () => import('../views/MineView.vue'),
    meta: { requiresAuth: true },
  },
  {
    path: '/records',
    name: 'records',
    component: () => import('../views/RecordsView.vue'),
    meta: { requiresAccount: true },
  },
  {
    path: '/messages',
    name: 'messages',
    component: () => import('../views/MessagesView.vue'),
    meta: { requiresAccount: true },
  },
  {
    path: '/developer',
    name: 'developer',
    component: () => import('../views/DeveloperView.vue'),
    meta: { requiresAccount: true },
  },
  {
    path: '/admin',
    name: 'admin',
    component: () => import('../views/AdminView.vue'),
    meta: { requiresUpload: true },
  },
  { path: '/:pathMatch(.*)*', redirect: '/' },
]

export const router = createRouter({
  history: createWebHistory(),
  routes,
  scrollBehavior: () => ({ top: 0 }),
})

router.beforeEach(async (to) => {
  const auth = useAuthStore()
  if (!auth.ready) await auth.restore()

  if (to.meta.requiresAuth && !auth.signedIn) {
    return { name: 'sign-in', query: { next: to.fullPath } }
  }
  // Guests may play but records, messages and developer flows need an account.
  if (to.meta.requiresAccount && !auth.isRegistered) {
    return { name: 'sign-in', query: { next: to.fullPath, upgrade: '1' } }
  }
  if (to.meta.requiresUpload && !auth.canUpload) {
    return { name: 'lobby' }
  }
  return true
})
