import { ref, computed } from 'vue'
import { defineStore } from 'pinia'
import { http } from '../utils/request'

// 用户信息接口
interface UserInfo {
  user_id: number
  account: string
  name: string
  policy_group_id: number
  is_admin: boolean
  token: string
}

// API响应接口
interface ApiResponse<T> {
  status: boolean
  message: string
  data: T
}

export const useUserStore = defineStore('user', () => {
  // 状态
  const userInfo = ref<UserInfo | null>(null)
  const isLoggedIn = ref(false)
  const isLoading = ref(false)
  const systemConfig = ref<any[]>([])
  const isSystemConfigLoaded = ref(false)
  // 用户信息上次成功拉取时间：路由守卫每次跳转都会调用 getUserInfo，
  // TTL 内直接复用，避免每次页面切换都打一次 /api/user/info
  const lastUserInfoAt = ref(0)
  // 上传/删除后递增，侧边栏容量监听它刷新（同页操作不切路由时 watch route 不触发）
  const usageVersion = ref(0)
  const bumpUsage = () => { usageVersion.value++ }
  const USER_INFO_TTL = 60_000

  // 计算属性
  const token = computed(() => userInfo.value?.token || '')
  const isAdmin = computed(() => userInfo.value?.is_admin || false)
  const userId = computed(() => userInfo.value?.user_id || 0)
  const userName = computed(() => userInfo.value?.name || '')
  const userAccount = computed(() => userInfo.value?.account || '')
  
  // 系统配置相关计算属性
  
  const isRegisterEnabled = computed(() => {
    const v = configValue('enable_register')
    return v === 'true' || v === '1'
  })
  
  
  
  
  // base_config 可能是 [{ConfigKey,Value}] 数组，也可能是 {key: value} 对象，统一读取
  const configValue = (key: string): string => {
    const raw: any = systemConfig.value as any
    if (Array.isArray(raw)) {
      const hit = raw.find((c: any) => c.ConfigKey === key || c.config_key === key || c.key === key)
      return hit ? String(hit.Value ?? hit.value ?? '') : ''
    }
    if (raw && typeof raw === 'object' && key in raw) return String(raw[key] ?? '')
    return ''
  }
  const siteName = computed(() => configValue('app_name') || '个人图床')
  const siteNotice = computed(() => configValue('site_notice'))
  const siteDescription = computed(() => configValue('site_description'))
  const icpNo = computed(() => configValue('icp_no'))

  const defaultStorageGB = computed(() => {
    const v = parseInt(configValue('default_storage_gb'), 10)
    return Number.isFinite(v) && v > 0 ? v : 0
  })

  // 从本地存储恢复token
  const initUserFromStorage = () => {
    const token = localStorage.getItem('token')
    
    if (token) {
      // 从localStorage恢复token，但需要重新获取用户信息来确保权限状态正确
      userInfo.value = { token } as UserInfo
      isLoggedIn.value = true
      return true
    } else {
      return false
    }
  }

  // 保存token到本地存储
  const saveTokenToStorage = (token: string) => {
    localStorage.setItem('token', token)
  }

  // 清除本地存储的token
  const clearTokenFromStorage = () => {
    localStorage.removeItem('token')
  }

  // 登录
  const login = async (username: string, password: string): Promise<ApiResponse<UserInfo>> => {
    isLoading.value = true
    try {
      const response = await http.post<ApiResponse<any>>('/api/login', {
        username,
        password
      })
      
      if (response.data.status) {
        const d = response.data.data
        userInfo.value = {
          user_id: d.user_id,
          account: d.account,
          name: d.name,
          policy_group_id: d.policy_group_id || 0,
          is_admin: d.is_admin,
          token: d.token
        } as UserInfo
        isLoggedIn.value = true
        saveTokenToStorage(d.token)
      }
      
      return response.data
    } catch (error: any) {
      throw error
    } finally {
      isLoading.value = false
    }
  }

  // 注册（与后端 /api/register 字段对齐：username/name/password）
  const register = async (username: string, password: string, name?: string): Promise<ApiResponse<UserInfo>> => {
    isLoading.value = true
    try {
      const response = await http.post<ApiResponse<any>>('/api/register', {
        username,
        name: name || username,
        password
      })
      if (response.data.status && response.data.data?.token) {
        const d = response.data.data
        userInfo.value = {
          user_id: d.user_id,
          account: d.account,
          name: d.name,
          policy_group_id: d.policy_group_id || 0,
          is_admin: !!d.is_admin,
          token: d.token
        } as UserInfo
        isLoggedIn.value = true
        saveTokenToStorage(d.token)
      }
      return response.data
    } finally {
      isLoading.value = false
    }
  }

  // 获取系统配置
  const getSystemInfo = async (): Promise<ApiResponse<any>> => {
    try {
      const response = await http.get<ApiResponse<any>>('/api/base_config')
      if (response.data && response.data.data) {
        systemConfig.value = response.data.data
        isSystemConfigLoaded.value = true
      }
      return response.data
    } catch (error: any) {
      throw error
    }
  }




  // 直接设置登录数据（用于注册后自动登录）
  const setLoginData = (token: string, userId: number, account: string, name: string) => {
    userInfo.value = {
      user_id: userId,
      account,
      name,
      policy_group_id: 0,
      is_admin: false,
      token
    } as UserInfo
    isLoggedIn.value = true
    saveTokenToStorage(token)
  }

  // 登出
  const logout = () => {
    userInfo.value = null
    isLoggedIn.value = false
    lastUserInfoAt.value = 0
    clearTokenFromStorage()
  }

  // 获取用户信息
  const getUserInfo = async (force: boolean = false): Promise<ApiResponse<UserInfo>> => {
    // TTL 内且已有完整用户信息时直接复用（路由切换高频调用此函数）
    if (!force && userInfo.value?.user_id && Date.now() - lastUserInfoAt.value < USER_INFO_TTL) {
      return { status: true, message: 'cached', data: userInfo.value }
    }
    try {
      const response = await http.get<any>('/api/user/info')

      if (response.data.status) {
        // 后端返回的数据结构是嵌套的，需要提取user对象
        const userData = response.data.data.user

        // 构建userInfo对象，保留token
        const currentToken = userInfo.value?.token || localStorage.getItem('token') || ''

        const newUserInfo = {
          user_id: userData.id,
          account: userData.account,
          name: userData.name,
          policy_group_id: userData.policy_group_id || 0,
          is_admin: userData.is_admin,
          token: currentToken
        }

        userInfo.value = newUserInfo
        lastUserInfoAt.value = Date.now()

        isLoggedIn.value = true
      } else {
      }
      return response.data
    } catch (error: any) {
      throw error
    }
  }

  // 更新用户信息
  const updateUserInfo = async (userData: Partial<UserInfo>): Promise<ApiResponse<UserInfo>> => {
    try {
      const response = await http.put<ApiResponse<UserInfo>>('/api/user/info', userData)
      if (response.data.status) {
        // 后端 /api/user/info 不返回 token，需保留本地现有 token，避免被 undefined 覆盖
        const currentToken = userInfo.value?.token || localStorage.getItem('token') || ''
        userInfo.value = { ...response.data.data, token: currentToken }
      }
      return response.data
    } catch (error: any) {
      throw error
    }
  }

  return {
    // 状态
    userInfo,
    isLoggedIn,
    isLoading,
    systemConfig,
    isSystemConfigLoaded,
    
    // 计算属性
    token,
    isAdmin,
    userId,
    userName,
    userAccount,
    
    // 系统配置相关计算属性
    isRegisterEnabled,
    siteName,
    siteNotice,
    siteDescription,
    icpNo,
    configValue,
    defaultStorageGB,
    
    // 方法
    login,
    register,
    logout,
    setLoginData,
    getUserInfo,
    updateUserInfo,
    getSystemInfo,
    initUserFromStorage,
    usageVersion,
    bumpUsage
  }
}) 
