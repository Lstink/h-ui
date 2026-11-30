import { createI18n } from "vue-i18n";
import { watch } from "vue";
import { useAppStore } from "@/store/modules/app";
import { store } from "@/store";

// 本地语言包
import enLocale from "./package/en";
import ruLocale from "./package/ru";
import zhCnLocale from "./package/zh-cn";

const messages = {
  en: {
    ...enLocale,
  },
  ru: {
    ...ruLocale,
  },
  "zh-cn": {
    ...zhCnLocale,
  },
};

const appStore = useAppStore(store);
const i18n = createI18n({
  legacy: false,
  locale: appStore.language,
  messages: messages,
  globalInjection: true,
});

watch(
  () => appStore.language,
  (language) => {
    i18n.global.locale.value = language;
    document.documentElement.lang = language;
  },
  { flush: "sync", immediate: true }
);

export default i18n;
