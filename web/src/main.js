import { createApp } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import App from './App.vue'
import Home from './views/Home.vue'
import AdminLayout from './views/admin/AdminLayout.vue'
import Login from './views/Login.vue'
import Accounts from './views/Accounts.vue'
import Tasks from './views/admin/Tasks.vue'
import Users from './views/admin/Users.vue'
import Vouchers from './views/admin/Vouchers.vue'
import { setUnauthorizedHandler } from './api'
import { authState, clearUser, ensureAuth } from './auth'
import { initI18n } from './i18n'
import './style.css'

initI18n()

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', component: Home },
    { path: '/login', component: Login, meta: { guest: true } },
    { path: '/admin/login', redirect: '/login' },
    {
      path: '/admin',
      component: AdminLayout,
      meta: { requiresAdmin: true },
      children: [
        { path: '', redirect: '/admin/accounts' },
        { path: 'accounts', component: Accounts },
        { path: 'tasks', component: Tasks },
        { path: 'users', component: Users },
        { path: 'vouchers', component: Vouchers },
      ],
    },
  ],
})

setUnauthorizedHandler(() => {
  clearUser()
  const path = router.currentRoute.value.path
  if (path !== '/login') {
    router.replace({ path: '/login', query: { redirect: router.currentRoute.value.fullPath } })
  }
})

// Every page needs to know who is signed in, so the guard checks once
// before the first navigation and pages just read authState.
router.beforeEach(async (to) => {
  const authed = await ensureAuth()
  if (to.meta.guest) {
    return authed ? (authState.isAdmin ? '/admin' : '/') : true
  }
  if (to.matched.some((r) => r.meta.requiresAdmin)) {
    if (!authed) return { path: '/login', query: { redirect: to.fullPath } }
    if (!authState.isAdmin) return '/'
  }
  return true
})

createApp(App).use(router).mount('#app')
