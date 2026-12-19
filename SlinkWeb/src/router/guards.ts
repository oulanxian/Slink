import type { Router } from 'vue-router'
import { useUserStore } from '../stores/user'
import { http } from '../utils/request'

const authRoutes = ['/admin']
const adminOnlyRoutes = [
  '/admin/users',
  '/admin/image-management',
  '/admin/console',
  '/admin/upload-policy',
  '/admin/settings',
  '/admin/storage',
]

export function setupRouterGuards(router: Router) {
  router.beforeEach(async (to, _from, next) => {
    if (to.path === '/init') {
      try {
        const response = await http.get('/api/init/status')
        if (response.data.code === 200 && response.data.data.is_initialized) {
          next('/')
          return
        }
      } catch {
        // 允许进入初始化页
      }
    }

    const userStore = useUserStore()
    if (!userStore.isLoggedIn) userStore.initUserFromStorage()

    if (userStore.isLoggedIn) {
      try {
        await userStore.getUserInfo()
      } catch (error: any) {
        // 只有 401（token 失效）才登出；断网/后端 500/重启等瞬时故障保留 token，
        // 页面内请求失败会各自提示，恢复后无需重新登录。
        if (error?.response?.status === 401) {
          userStore.logout()
          if (to.path !== '/') {
            next('/')
            return
          }
        }
      }
    }

    if (to.path === '/' && userStore.isLoggedIn && userStore.userInfo?.user_id) {
      next('/admin')
      return
    }
    if (authRoutes.some((r) => to.path.startsWith(r)) && !userStore.isLoggedIn) {
      next('/')
      return
    }
    if (adminOnlyRoutes.some((r) => to.path.startsWith(r)) && !userStore.isAdmin) {
      next('/admin')
      return
    }
    next()
  })
}
