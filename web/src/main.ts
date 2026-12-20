import { createApp } from 'vue';
import { pinia } from './pinia';
import App from './App.vue';
import { makeRouter } from './router';
import './styles/tokens.css';
import './styles/base.css';
import './styles/dialog.css';
import { setApi } from './api/inject';
import { createApi } from './api/http';
import { mountApp } from './boot';
import { bindAppHeight } from './composables/viewportHeight';

function bootstrap() {
  bindAppHeight();
  const app = createApp(App);
  app.use(pinia);
  setApi(createApi({ fetch: globalThis.fetch.bind(globalThis) }));
  app.use(makeRouter());
  app.mount('#app');
  // 告知内联看门狗：启动真正走完了，不要再报挂起。
  window.__litepanelReady = true;
}

mountApp({
  boot: bootstrap,
  onError: (e) => {
    // 同时报给 window.onerror：内联钩子已把内容画到页面上，这里留扩展点。
    console.error('[litepanel] 启动失败', e);
  },
});
