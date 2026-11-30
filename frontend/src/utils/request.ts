import axios, { InternalAxiosRequestConfig, AxiosResponse } from "axios";
import { useAccountStoreHook } from "@/store/modules/account";
import i18n from "@/lang";
import { resolveApiError } from "@/lang/apiErrors";

const dynamicBase = (window as any).__dynamic_base__ || "";
// 创建 axios 实例
const service = axios.create({
  baseURL: `${dynamicBase}${import.meta.env.VITE_APP_BASE_API}`,
  timeout: 50000,
  headers: { "Content-Type": "application/json;charset=utf-8" },
});

// 请求拦截器
service.interceptors.request.use(
  (config: InternalAxiosRequestConfig) => {
    const accountStore = useAccountStoreHook();
    if (accountStore.token) {
      config.headers.Authorization = accountStore.token;
    }
    return config;
  },
  (error: any) => {
    return Promise.reject(error);
  }
);

interface ApiResponse {
  code?: number | string;
  message?: string;
  msg?: string;
}

async function readApiResponse(
  data: unknown
): Promise<ApiResponse | undefined> {
  if (data instanceof Blob && data.type.split(";")[0] === "application/json") {
    try {
      data = JSON.parse(await data.text());
    } catch {
      return undefined;
    }
  }
  if (data && typeof data === "object" && "code" in data) {
    return data as ApiResponse;
  }
  return undefined;
}

function reportFailure(payload: ApiResponse | undefined, fallback: string) {
  const { t } = i18n.global;
  const error = resolveApiError(payload?.message ?? payload?.msg);
  const message = error ? t(error.key, error.params ?? {}) : t(fallback);
  if (payload?.code === "A0230") {
    ElMessageBox.confirm(t("apiErrors.sessionExpired"), t("common.warning"), {
      confirmButtonText: t("common.confirm"),
      cancelButtonText: t("common.cancel"),
      type: "warning",
    })
      .then(() => {
        localStorage.clear();
        window.location.href = `${dynamicBase}/`;
      })
      .catch(() => {});
  } else {
    ElMessage.error(message);
  }
  return Promise.reject(new Error(message));
}

service.interceptors.response.use(
  async (response: AxiosResponse) => {
    const { data } = response;
    const payload = await readApiResponse(data);
    if (payload?.code === 20000) return data;
    if (!payload && (data instanceof ArrayBuffer || data instanceof Blob)) {
      return response;
    }
    return reportFailure(payload, "apiErrors.unexpected");
  },
  async (error: unknown) => {
    if (axios.isCancel(error)) return Promise.reject(error);
    if (!axios.isAxiosError(error)) {
      return reportFailure(undefined, "apiErrors.unexpected");
    }

    const payload = await readApiResponse(error.response?.data);
    const status = error.response?.status;
    if (status === 401) return reportFailure(payload, "apiErrors.unauthorized");
    if (status === 403)
      return reportFailure(payload, "apiErrors.permissionDenied");
    if (status) return reportFailure(payload, "apiErrors.unexpected");
    if (error.code === "ECONNABORTED" || error.code === "ETIMEDOUT") {
      return reportFailure(undefined, "apiErrors.requestTimedOut");
    }
    return reportFailure(undefined, "apiErrors.connectionFailed");
  }
);

// 导出 axios 实例
export default service;
