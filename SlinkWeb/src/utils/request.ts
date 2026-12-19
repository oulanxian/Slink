import axios from 'axios'
import type { AxiosInstance, AxiosRequestConfig, AxiosResponse, AxiosProgressEvent, InternalAxiosRequestConfig } from 'axios'
import { useUserStore } from '../stores/user'

// 与后端同域部署时留空；本地 Vite 开发见 vite.config 的 /api 代理。需跨域时设 VITE_API_BASE。
const baseURL = import.meta.env.VITE_API_BASE ?? ''
const request: AxiosInstance = axios.create({
  baseURL,
  timeout: 10000,
  headers: { 'Content-Type': 'application/json' },
})

request.interceptors.request.use(
  (config: InternalAxiosRequestConfig) => {
    const token = useUserStore().token
    if (token) config.headers.set('Authorization', `Bearer ${token}`)
    return config
  },
  (error: any) => Promise.reject(error)
)

/** 登录/注册接口本身的 401 是「账号或密码错误」，不能当作会话过期处理 */
function isAuthEntryRequest(url?: string): boolean {
  return !!url && /\/api\/(login|register)(\?|$)/.test(url)
}

/** 后端 status 历史上 bool / "success" 混用，拦截器统一归一化为 boolean */
function normalizeStatus(data: any): void {
  if (data && typeof data === 'object' && 'status' in data && typeof data.status !== 'boolean') {
    data.status = data.status === 'success' || data.status === 200 || data.status === 'true'
  }
}

request.interceptors.response.use(
  (response: AxiosResponse) => {
    normalizeStatus(response.data)
    return response
  },
  (error: any) => {
    normalizeStatus(error?.response?.data)
    if (error.response?.status === 401 && !isAuthEntryRequest(error.config?.url)) {
      useUserStore().logout()
      if (typeof window !== 'undefined' && window.location.pathname !== '/') {
        window.location.assign('/')
      }
    }
    return Promise.reject(error)
  }
)

export const http = {
  get<T = any>(url: string, config?: AxiosRequestConfig): Promise<AxiosResponse<T>> {
    return request.get(url, config)
  },
  getBlob(url: string, config?: AxiosRequestConfig): Promise<AxiosResponse<Blob>> {
    return request.get<Blob>(url, { ...config, responseType: 'blob', timeout: config?.timeout ?? 0 })
  },
  post<T = any>(url: string, data?: any, config?: AxiosRequestConfig): Promise<AxiosResponse<T>> {
    return request.post(url, data, config)
  },
  put<T = any>(url: string, data?: any, config?: AxiosRequestConfig): Promise<AxiosResponse<T>> {
    return request.put(url, data, config)
  },
  delete<T = any>(url: string, config?: AxiosRequestConfig): Promise<AxiosResponse<T>> {
    return request.delete(url, config)
  },
  /** 文件上传：不设超时（大图/慢上行 10s 必挂）；signal 用于真取消 */
  upload<T = any>(
    url: string,
    file: File,
    onProgress?: (progress: number) => void,
    fieldName: string = 'file',
    strategyId?: number,
    signal?: AbortSignal
  ): Promise<AxiosResponse<T>> {
    const formData = new FormData()
    formData.append(fieldName, file)
    if (strategyId !== undefined) formData.append('strategy_id', strategyId.toString())
    onProgress?.(0)
    return request.post(url, formData, {
      timeout: 0,
      signal,
      headers: { 'Content-Type': 'multipart/form-data' },
      onUploadProgress: (e: AxiosProgressEvent) => {
        if (onProgress && e.total) onProgress(Math.round((e.loaded * 100) / e.total))
      },
    })
  },
}

export default request
