import { createRouter, createWebHistory } from 'vue-router'
import { setupRouterGuards } from './guards'

// 路由懒加载：访客打开首页不再下载管理员全套代码
const router = createRouter({
  history: createWebHistory(import.meta.env.BASE_URL),
  routes: [
    { path: '/', name: 'index', component: () => import('../components/Slink.vue') },
    { path: '/init', name: 'init-setup', component: () => import('../components/InitSetup.vue') },
    {
      path: '/share/:code',
      name: 'share-view',
      component: () => import('../components/user/ShareView.vue'),
    },
    {
      path: '/admin',
      name: 'admin',
      component: () => import('../components/UserHome.vue'),
      children: [
        { path: '', name: 'admin-upload', component: () => import('../components/user/UploadPage.vue') },
        { path: 'watermark', name: 'admin-watermark', component: () => import('../components/user/WatermarkPage.vue') },
        { path: 'dashboard', name: 'admin-dashboard', component: () => import('../components/user/Dashboard.vue') },
        { path: 'images', name: 'admin-images', component: () => import('../components/user/MyImages.vue') },
        { path: 'photos', name: 'admin-photos', component: () => import('../components/user/Photos.vue') },
        { path: 'me', name: 'admin-me', component: () => import('../components/user/MobileMe.vue') },
        { path: 'tokens', name: 'admin-tokens', component: () => import('../components/user/TokenManagement.vue') },
        { path: 'shares', name: 'admin-shares', component: () => import('../components/user/ShareManagement.vue') },
        { path: 'basic-settings', name: 'admin-basic-settings', component: () => import('../components/user/BasicSettings.vue') },
        { path: 'api-reference', name: 'admin-api-reference', component: () => import('../components/user/ApiReference.vue') },
        { path: 'image-management', name: 'admin-image-management', component: () => import('../components/admin/ImageManagement.vue') },
        { path: 'console', name: 'admin-console', component: () => import('../components/admin/SystemConsole.vue') },
        { path: 'storage', name: 'admin-storage', component: () => import('../components/admin/StorageStrategy.vue') },
        { path: 'storage/create', name: 'admin-storage-create', component: () => import('../components/admin/StorageStrategyEdit.vue') },
        { path: 'storage/edit/:id', name: 'admin-storage-edit', component: () => import('../components/admin/StorageStrategyEdit.vue') },
        { path: 'upload-policy', name: 'admin-upload-policy', component: () => import('../components/admin/UploadPolicySettings.vue') },
        { path: 'settings', name: 'admin-settings', component: () => import('../components/admin/SystemSettings.vue') },
        { path: 'users', name: 'admin-users', component: () => import('../components/admin/UserManagement.vue') },
        { path: 'users/create', name: 'admin-users-create', component: () => import('../components/admin/UserEdit.vue') },
        { path: 'users/edit/:id', name: 'admin-users-edit', component: () => import('../components/admin/UserEdit.vue') },
        { path: 'plugins', name: 'admin-plugins', component: () => import('../components/admin/Plugins.vue') },
      ],
    },
    {
      path: '/:pathMatch(.*)*',
      name: 'not-found',
      component: () => import('../components/NotFound.vue'),
    },
  ],
})

setupRouterGuards(router)
export default router
