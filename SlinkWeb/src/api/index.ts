import request, { http } from '../utils/request'

// API响应接口
interface ApiResponse<T> {
  // 拦截器已把后端 bool/"success" 归一化为 boolean，error/msg 归一化到 message
  status: boolean
  message: string
  error?: string
  data: T
}

// 用户配置接口
interface UserConfig {
  default_permission: number
  default_strategy: number
  is_auto_clear_preview: number
  pasted_action: number
}

// 存储策略接口
interface StorageStrategy {
  id: number
  name: string
  introduction: string
  key: string
}

// 用户信息接口（登录名存于 account；历史上曾用 email 字段名）
interface UserInfo {
  id: number
  user_id: number
  account: string
  name: string
  capacity: number
  created_at: string
  image_nums: number
  is_admin: boolean
  registered_ip: string
  token: string
}

// 完整的用户信息响应接口
interface UserInfoResponse {
  config: UserConfig
  strategies: StorageStrategy[]
  user: UserInfo
}

// 图片链接接口
interface ImageLinks {
  bbcode: string
  html: string
  markdown: string
  markdown_with_link: string
  thumbnail_url: string
  url: string
}

// 图片信息接口
interface ImageInfo {
  id: number
  pathname: string
  origin_name: string
  size: number
  mimetype: string
  md5: string
  sha1: string
  links: ImageLinks
}

// 上传进度回调
type UploadProgressCallback = (progress: number) => void

// 认证相关API
export const authAPI = {
  // 登录
  login: (username: string, password: string) => {
    return http.post<ApiResponse<UserInfo>>('/api/login', { username, password })
  },

  // 注册（与后端 /api/register 字段对齐）
  register: (username: string, password: string, name?: string) => {
    return http.post<ApiResponse<UserInfo>>('/api/register', {
      username,
      password,
      name: name || username
    })
  },


}

// 用户相关API
export const userAPI = {
  // 获取用户信息
  getUserInfo: () => {
    return http.get<ApiResponse<UserInfoResponse>>('/api/user/info')
  },

  // 获取用户配置
  getUserConfig: () => {
    return http.get<ApiResponse<UserConfig>>('/api/user/config')
  },

  // 获取用户仪表盘数据
  getDashboardData: () => {
    return http.get<ApiResponse<{
      dashboard: {
        image_count: number
        today_upload_count: number
        used_size_mb: number
      }
    }>>('/api/user/dashboard')
  },

  // 更新用户信息
  updateUserInfo: (userData: Partial<UserInfo>) => {
    return http.put<ApiResponse<UserInfo>>('/api/user/info', userData)
  },

  // 修改密码（走 PUT /api/user/info，后端校验旧密码）
  changePassword: (oldPassword: string, newPassword: string) => {
    return http.put<ApiResponse<any>>('/api/user/info', {
      old_password: oldPassword,
      password: newPassword
    })
  }
}

// 图片相关API
export const imageAPI = {
  // 上传单张图片
  uploadImage: (file: File, onProgress?: UploadProgressCallback, strategyId?: number, signal?: AbortSignal) => {
    return http.upload<ApiResponse<ImageInfo>>('/api/image/upload', file, onProgress, 'image', strategyId, signal)
  },


  // 获取图片列表（分页）
  getImageList: (page: number = 1, limit: number = 20, keyword?: string) => {
    const params: Record<string, string | number> = { page, limit }
    if (keyword?.trim()) {
      // 服务端搜索参数（后端支持后即生效；不支持时前端对当前页再过滤兜底）
      params.keyword = keyword.trim()
      params.search = keyword.trim()
    }
    return http.get<ApiResponse<ImageInfo[]> & { total: number; page: number; limit: number }>('/api/image/list', { params })
  },

  // 删除图片
  deleteImage: (imageId: number) => {
    return http.delete<ApiResponse<any>>(`/api/image/${imageId}`)
  },

  // 从 URL 上传图片（失败由用户手动重试）
  uploadFromUrl: (data: { url: string; strategy_id?: number }) => {
    return http.post<ApiResponse<ImageInfo>>('/api/image/upload-url-v2', data, { timeout: 0 })
  },

  // 批量删除图片
  batchDeleteImages: (imageIds: number[]) => {
    return http.post<ApiResponse<any>>('/api/image/batch-delete', { image_ids: imageIds })
  },

  // 重命名图片
  renameImage: (imageId: number, newName: string) => {
    return http.put<ApiResponse<any>>(`/api/image/${imageId}/rename`, { new_name: newName })
  },

  // 生成二维码
  generateQRCode: (imageId: number) => {
    return http.get<Blob>(`/api/image/${imageId}/qrcode`, { responseType: 'blob' })
  },

  // 生成二维码 Base64
  generateQRCodeBase64: (imageId: number) => {
    return http.get<ApiResponse<{ qrcode: string; url: string }>>(`/api/image/${imageId}/qrcode-base64`)
  },

  /** 全局上传策略（含水印配置），需登录；与管理员「上传策略」同源数据 */
  getUploadGroupConfig: () => {
    return http.get<ApiResponse<Record<string, unknown>>>('/api/image/config')
  }
}

// 管理员相关API
export const adminAPI = {
  // 获取所有用户列表
  getAllUsers: () => {
    return http.get<ApiResponse<UserInfo[]>>('/api/admin/users')
  },

  // 获取指定用户
  getUser: (userId: number) => {
    return http.get<ApiResponse<UserInfo>>(`/api/admin/users/${userId}`)
  },

  // 更新用户
  updateUser: (userId: number, userData: any) => {
    return http.put<ApiResponse<any>>(`/api/admin/users/${userId}`, userData)
  },

  // 删除用户
  deleteUser: (userId: number) => {
    return http.delete<ApiResponse<any>>(`/api/admin/users/${userId}`)
  },


  // 获取系统统计信息
  getSystemStats: () => {
    return http.get<ApiResponse<any>>('/api/admin/stats')
  },

  // 获取所有图片列表（管理员）
  getAllImages: (page: number = 1, limit: number = 20, userId?: number, keyword?: string) => {
    const params: any = { page, limit }
    if (userId) {
      params.user_id = userId
    }
    if (keyword?.trim()) {
      params.keyword = keyword.trim()
      params.search = keyword.trim()
    }
    return http.get<ApiResponse<ImageInfo[]> & { total: number; page: number; limit: number }>('/api/admin/images', {
      params
    })
  },

  // 获取指定用户的图片列表
  getUserImages: (userId: number, page: number = 1, limit: number = 20) => {
    return http.get<ApiResponse<ImageInfo[]>>(`/api/admin/users/${userId}/images`, {
      params: { page, limit }
    })
  },


  // 获取系统配置
  getSystemConfigs: () => {
    return http.get<ApiResponse<any>>('/api/admin/configs')
  },

  // 更新系统配置
  updateSystemConfigs: (configs: any) => {
    return http.put<ApiResponse<any>>('/api/admin/configs', configs)
  },

  getUserStrategies: (userId: number) => {
    return http.get<ApiResponse<{ strategies: StorageStrategy[]; strategy_ids: number[] }>>(`/api/admin/users/${userId}/strategies`)
  },
  assignStrategiesToUser: (userId: number, strategyIds: number[]) => {
    return http.post<ApiResponse<any>>(`/api/admin/users/${userId}/strategies`, { strategy_ids: strategyIds })
  },
  removeUserStrategy: (userId: number, strategyId: number) => {
    return http.delete<ApiResponse<any>>(`/api/admin/users/${userId}/strategies/${strategyId}`)
  },
  // 上传策略组
  getPolicyGroups: () => {
    return http.get<ApiResponse<any[]>>('/api/admin/policy-groups')
  },
  createPolicyGroup: (data: { name: string; description: string; config: any }) => {
    return http.post<ApiResponse<any>>('/api/admin/policy-groups', data)
  },
  updatePolicyGroup: (id: number, data: { name?: string; description?: string; config?: any }) => {
    return http.put<ApiResponse<any>>(`/api/admin/policy-groups/${id}`, data)
  },
  setDefaultPolicyGroup: (id: number) => {
    return http.put<ApiResponse<any>>(`/api/admin/policy-groups/${id}/set-default`)
  },
  deletePolicyGroup: (id: number) => {
    return http.delete<ApiResponse<any>>(`/api/admin/policy-groups/${id}`)
  },
  getPolicyGroup: (id: number) => {
    return http.get<ApiResponse<any>>(`/api/admin/policy-groups/${id}`)
  },
  setUserPolicyGroup: (userId: number, policyGroupId: number) => {
    return http.put<ApiResponse<any>>(`/api/admin/users/${userId}/policy-group`, { policy_group_id: policyGroupId })
  },
  getUploadPolicy: () => {
    return http.get<ApiResponse<any>>('/api/admin/upload-policy')
  },

  updateUploadPolicy: (data: Record<string, unknown>) => {
    return http.put<ApiResponse<any>>('/api/admin/upload-policy', data)
  },

  /** 全量 zip：config 目录、SQLite 数据文件、static 本地图 */
  exportFullBackup: () => {
    return http.getBlob('/api/admin/backup/export')
  },
  importFullBackup: (file: File) => {
    const formData = new FormData()
    formData.append('file', file)
    formData.append('confirm', 'RESTORE')
    return request.post<BackupImportResult>('/api/admin/backup/import', formData, {
      timeout: 0,
      // 必须覆盖实例默认的 application/json，否则 FormData 被序列化成 JSON，
      // 后端 ParseMultipartForm 必然 400；不写 boundary，浏览器自动补
      headers: { 'Content-Type': 'multipart/form-data' },
      maxContentLength: Infinity,
      maxBodyLength: Infinity
    })
  }
}

/** 与 Gin `admin/backup/import` 返回的 JSON 一致 */
export interface BackupImportResult {
  status: boolean
  message?: string
  error?: string
}

// 存储策略接口
interface StorageStrategy {
  id: number
  name: string
  introduction: string
  key: string
  configs: Record<string, unknown>
  image_count: number
  total_size: number
  used_size_mb: number
}

// 存储策略配置接口
interface StorageConfig {
  url: string
  root: string
  queries: Record<string, string> | null
  auth_type: string
}

// 系统设置相关API
export const systemAPI = {
  // 获取存储策略列表
  getStorageStrategies: () => {
    return http.get<ApiResponse<StorageStrategy[]>>('/api/storages/strategies')
  },

  // 创建存储策略
  createStorageStrategy: (strategy: {
    name: string
    introduction: string
    key: string
    configs: StorageConfig
  }) => {
    return http.post<ApiResponse<StorageStrategy>>('/api/storages/strategies', strategy)
  },

  // 更新存储策略
  updateStorageStrategy: (id: number, strategy: {
    name: string
    introduction: string
    key: string
    configs: StorageConfig
  }) => {
    return http.put<ApiResponse<StorageStrategy>>(`/api/storages/strategies/${id}`, strategy)
  },

  // 删除存储策略
  deleteStorageStrategy: (id: number) => {
    return http.delete<ApiResponse<any>>(`/api/storages/strategies/${id}`)
  },

  // 获取存储策略详情
  getStorageStrategyDetail: (id: number) => {
    return http.get<ApiResponse<StorageStrategy>>(`/api/storages/strategies/${id}`)
  }
}


// 个人访问令牌（PAT）
export interface PersonalToken {
  id: number
  api_name: string
  /** 列表里只是令牌前缀（带 ...），完整令牌仅创建时返回一次 */
  token: string
  expires_at?: string | null
  last_used_at?: string | null
  created_at: string
}
export const tokenAPI = {
  list: () => http.get<ApiResponse<PersonalToken[]>>('/api/tokens/'),
  create: (apiName: string) =>
    http.post<ApiResponse<PersonalToken>>('/api/tokens/', { api_name: apiName }),
  remove: (id: number) => http.delete<ApiResponse<any>>(`/api/tokens/${id}`),
}

// 图片分享
export interface ShareItem {
  id: number
  share_code: string
  share_url: string
  image_id: number
  image_name: string
  password_enabled: boolean
  expires_at: string | null
  view_count: number
  max_views: number
  is_active: boolean
  is_expired: boolean
  created_at: string
}
export const shareAPI = {
  create: (data: { image_id: number; password?: string; expires_in?: number; max_views?: number }) =>
    http.post<ApiResponse<any>>('/api/shares/', data),
  listMine: () => http.get<ApiResponse<ShareItem[]>>('/api/shares/my'),
  remove: (id: number) => http.delete<ApiResponse<any>>(`/api/shares/${id}`),
  setActive: (id: number, isActive: boolean) =>
    http.put<ApiResponse<any>>(`/api/shares/${id}/status`, { is_active: isActive }),
  // 公开访问分享（有密码时传 password）
  view: (code: string, password?: string) =>
    http.post<ApiResponse<any>>(`/api/share/${encodeURIComponent(code)}`, password ? { password } : {}),
}

// 照片智能（EXIF 时间线/回忆/智能相册/重复图）
export interface PhotoItem {
  id: number
  url: string
  thumbnail_url?: string
  origin_name?: string
  taken_at?: number | string
  width?: number
  height?: number
  /** 语义搜索相关度（0~1），仅搜索/相似结果有 */
  score?: number
}
export interface TimelineGroup {
  date: string
  images: PhotoItem[]
}
export interface PhotoMemory {
  key: string
  title: string
  subtitle?: string
  count?: number
  cover_url?: string
  images?: PhotoItem[]
}
export interface SmartAlbum {
  key: string
  name: string
  count?: number
  cover_url?: string
}
export interface DuplicateGroup {
  images: PhotoItem[]
  max_distance?: number
}
export const photoAPI = {
  timeline: (limit = 100, before?: number) => {
    const params: Record<string, number> = { limit }
    if (before) params.before = before
    return http.get<ApiResponse<{ groups: TimelineGroup[]; has_more: boolean; next_before?: number }>>(
      '/api/photos/timeline',
      { params }
    )
  },
  memories: () =>
    http.get<ApiResponse<{ memories: PhotoMemory[] }>>('/api/photos/memories'),
  smartAlbums: () =>
    http.get<ApiResponse<{ albums: SmartAlbum[] }>>('/api/photos/albums/smart'),
  smartAlbumImages: (key: string, page = 1, limit = 60) =>
    http.get<ApiResponse<{ images: PhotoItem[]; total: number }>>(
      `/api/photos/albums/smart/${encodeURIComponent(key)}/images`,
      { params: { page, limit } }
    ),
  duplicates: () =>
    http.get<ApiResponse<{ groups: DuplicateGroup[] }>>('/api/photos/duplicates'),
  /** 管理员：为存量图片回填 EXIF 元数据 */
  backfill: () =>
    http.post<ApiResponse<{ queued: number }>>('/api/admin/photos/backfill'),
  /** 文本语义搜索（需 semantic-search 插件运行中，否则 503 semantic_search_unavailable） */
  search: (q: string, limit = 60) =>
    http.get<ApiResponse<{ images: PhotoItem[] }>>('/api/photos/search', { params: { q, limit } }),
  /** 以图搜图（同上） */
  similar: (id: number, limit = 60) =>
    http.get<ApiResponse<{ images: PhotoItem[] }>>(`/api/photos/${id}/similar`, { params: { limit } }),
  /** 管理员：为存量图片建立语义索引 */
  embedBackfill: () =>
    http.post<ApiResponse<{ queued: number }>>('/api/admin/photos/embed-backfill'),
}

// 插件（AI 等能力按需安装，核心保持小体积）
export interface PluginItem {
  id: string
  name: string
  description?: string
  version?: string
  size_mb?: number
  memory_mb?: number
  capabilities?: string[]
  installed?: boolean
  running?: boolean
  healthy?: boolean
  available?: boolean
}
export const pluginAPI = {
  list: () => http.get<ApiResponse<{ plugins: PluginItem[] }>>('/api/admin/plugins'),
  install: (id: string) =>
    http.post<ApiResponse<any>>(`/api/admin/plugins/${encodeURIComponent(id)}/install`, {}, { timeout: 0 }),
  start: (id: string) =>
    http.post<ApiResponse<any>>(`/api/admin/plugins/${encodeURIComponent(id)}/start`),
  stop: (id: string) =>
    http.post<ApiResponse<any>>(`/api/admin/plugins/${encodeURIComponent(id)}/stop`),
  uninstall: (id: string) =>
    http.post<ApiResponse<any>>(`/api/admin/plugins/${encodeURIComponent(id)}/uninstall`),
  capabilities: () =>
    http.get<ApiResponse<{ capabilities: Array<{ plugin_id: string; plugin_name?: string; capability: string; available?: boolean }> }>>(
      '/api/plugins/capabilities'
    ),
}

// 初始化相关API
export const initAPI = {
  // 获取初始化状态
  getInitStatus: () => {
    return http.get<ApiResponse<{ is_initialized: boolean; admin_account?: string; admin_email?: string }>>('/api/init/status')
  },

  // 执行初始化设置
  performSetup: (data: {
    admin_account: string
    admin_password: string
    database_config: any
    cache_type: string
    cache_path?: string
    redis_host?: string
    redis_port?: number
    redis_password?: string
    redis_db?: number
  }) => {
    return http.post<ApiResponse<any>>('/api/init/setup', data, { timeout: 60000 })
  },

  // 测试数据库连接
  testDatabaseConnection: (config: any) => {
    return http.post<ApiResponse<{ success: boolean }>>('/api/init/test-db', config, { timeout: 30000 })
  },

  // 测试Redis连接
  testRedisConnection: (config: { host: string; port: number; password: string; db: number }) => {
    return http.post<ApiResponse<{ success: boolean }>>('/api/init/test-redis', config, { timeout: 30000 })
  }
}

export default {
  auth: authAPI,
  user: userAPI,
  image: imageAPI,
  admin: adminAPI,
  system: systemAPI,
  token: tokenAPI,
  share: shareAPI,
  init: initAPI
} 