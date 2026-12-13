import { describe, expect, it } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import { createRouter, createMemoryHistory, type RouteRecordRaw } from 'vue-router';
import { createPinia } from 'pinia';
import App from '../App.vue';
import { metricsState } from '../composables/useMetrics';
import type { Snapshot } from '../api/metrics';

// 断点分支渲染是 M1-T8 的核心验收（设计 16.1）：
//   ≥1200  PC   ：左 60px 图标条 + 中栏 + 右 128px 常驻仪表轨
//   768–1199 平板：左栏维持图标条，右栏改为可拉出的抽屉
//   <768   手机  ：顶栏一行 = 左侧「当前页图标」下拉按钮 + 右侧竖直条（4 指标 + 分隔 + 每块盘）；无独立指标区
const Blank = { template: '<div class="view" />' };
const routes: RouteRecordRaw[] = [
  { path: '/', redirect: '/quick' },
  { path: '/quick', name: 'quick', component: Blank, meta: { title: '快捷命令' } },
  { path: '/term', name: 'term', component: Blank, meta: { title: '终端' } },
  { path: '/files', name: 'files', component: Blank, meta: { title: '文件管理' } },
  { path: '/downloads', name: 'downloads', component: Blank, meta: { title: '下载' } },
  { path: '/settings', name: 'settings', component: Blank, meta: { title: '设置' } },
  { path: '/login', name: 'login', component: Blank, meta: { title: '登录', bare: true } },
];

async function mountApp(width: number, path = '/quick') {
  Object.defineProperty(window, 'innerWidth', { value: width, configurable: true });
  window.dispatchEvent(new Event('resize'));

  const router = createRouter({ history: createMemoryHistory(), routes });
  await router.push(path);
  await router.isReady();

  const w = mount(App, {
    global: { plugins: [router, createPinia()] },
    attachTo: document.body,
  });
  return { w, router };
}

describe('App 三栏骨架的断点分支', () => {
  it('PC：图标条 + 内容 + 常驻仪表轨三栏并排', async () => {
    const { w } = await mountApp(1400);
    expect(w.find('.side-nav').exists()).toBe(true);
    expect(w.find('.right-rail').exists()).toBe(true);
    expect(w.find('.mobile-tabmenu').exists()).toBe(false);
  });

  it('平板：保留图标条，右栏退成抽屉（默认收起，可拉出）', async () => {
    const { w } = await mountApp(1000);
    expect(w.find('.side-nav').exists()).toBe(true);
    const rail = w.find('.right-rail');
    expect(rail.exists()).toBe(true);
    expect(rail.classes()).toContain('drawer');
    expect(rail.classes()).not.toContain('open');

    await w.get('.rail-drawer-toggle').trigger('click');
    expect(w.get('.right-rail').classes()).toContain('open');
  });

  it('手机：顶栏含下拉按钮与 5 根竖直条 + 1 根分隔线，无左栏无右栏', async () => {
    const { w } = await mountApp(375);
    expect(w.find('.mobile-topbar').exists()).toBe(true);
    expect(w.find('.mobile-tabmenu').exists()).toBe(true);
    // 6 格里第 5 格是分隔线，不是指标。写成"6 根竖直条"曾把一个 bug
    // 钉成预期：模板按索引画分隔线、数据里又留了一格 {name:'sep'}，
    // 于是手机上多出一根叫 sep、值 0% 的"指标"。
    expect(w.findAll('.mobile-topbar .tick').length).toBe(5);
    expect(w.findAll('.mobile-topbar .vb-sep').length).toBe(1);
    const names = w.findAll('.mobile-topbar .tick-n').map((n) => n.text());
    expect(names).not.toContain('sep');
    expect(w.find('.side-nav').exists()).toBe(false);
    expect(w.find('.right-rail').exists()).toBe(false);
  });

  // 手机顶栏要跟右栏一样把**每块盘**都画出来：只画占用率最高的一块，
  // 用户看到的就是"另一块盘不见了"。
  it('手机：两块盘就有两根盘竖条（按占用率从高到低）', async () => {
    metricsState.value.snapshot = {
      seq: 1, ts: 1, warming: false,
      cpu: { percent: 10, cores_total: 4, load1: 0, load5: 0, load15: 0 },
      mem: { total: 1, available: 1, used: 0, percent: 20, swap_total: 0, swap_used: 0, swap_percent: 0 },
      disks: [
        { mountpoint: '/', device: 'sda1', fstype: 'ext4', total: 1, used: 0.6, free: 0.4, percent: 60 },
        { mountpoint: '/DISK', device: 'sdb1', fstype: 'ext4', total: 1, used: 0.2, free: 0.8, percent: 20 },
      ],
      gpu: null, power: null,
    } as Snapshot;
    const { w } = await mountApp(375);
    const names = w.findAll('.mobile-topbar .tick-n').map((n) => n.text());
    expect(names).toEqual(['CPU', '内存', '功耗', '显存', '/', '/DISK']);
    expect(w.findAll('.mobile-topbar .tick').length).toBe(6);
    expect(w.findAll('.mobile-topbar .vb-sep').length).toBe(1);
    metricsState.value.snapshot = null;
  });

  // 手机顶栏的读数单位必须与电脑端一致：功耗写瓦（不是百分比），
  // 温度写在 CPU 与显存下面。这两条都曾经是"电脑有、手机没有"。
  it('手机：功耗写瓦、CPU 与显存带温度', async () => {
    metricsState.value.snapshot = {
      seq: 1, ts: 1, warming: false,
      cpu: { percent: 42, cores_total: 16, load1: 1, load5: 1, load15: 1, temp_c: 55.4 },
      mem: { total: 1, available: 1, used: 0, percent: 20, swap_total: 0, swap_used: 0, swap_percent: 0 },
      disks: [
        { mountpoint: '/', device: 'sda1', fstype: 'ext4', total: 1, used: 0.6, free: 0.4, percent: 60 },
      ],
      gpu: { available: true, used: 2e9, total: 8e9, vram_percent: 25, temp_c: 57 },
      power: { available: true, watts: 116.4, max_watts: 275, cpu_watts: 51, gpu_watts: 65 },
    } as Snapshot;
    const { w } = await mountApp(375);

    const values = w.findAll('.mobile-topbar .tick-v').map((v) => v.text());
    expect(values[2]).toBe('116W'); // 不是 42%
    const subs = w.findAll('.mobile-topbar .tick-s').map((v) => v.text());
    expect(subs[0]).toBe('55°C');
    expect(subs[3]).toBe('57°C');
    metricsState.value.snapshot = null;
  });

  it('手机顶栏的下拉按钮图标随当前页变化', async () => {
    const { w, router } = await mountApp(375, '/term');
    const before = w.get('.mobile-tabmenu .trigger').html();
    await router.push('/settings');
    await w.vm.$nextTick();
    const after = w.get('.mobile-tabmenu .trigger').html();
    expect(before).not.toBe(after);
  });

  it('手机下拉展开后能切到五个标签页', async () => {
    const { w, router } = await mountApp(375);
    await w.get('.mobile-tabmenu .trigger').trigger('click');
    const items = w.findAll('.mobile-tabmenu .menu .item');
    expect(items.length).toBe(5);
    await items[3].trigger('click');
    await flushPromises(); // router.push 是异步的
    expect(router.currentRoute.value.name).toBe('downloads');
  });

  it('PC 图标条是纯图标：5 个按钮，带中文 title 提示，不带可见文字', async () => {
    const { w } = await mountApp(1400);
    const tabs = w.findAll('.side-nav .tab');
    expect(tabs.length).toBe(5);
    for (const t of tabs) {
      expect(t.attributes('title')).toBeTruthy();
      expect(t.text()).toBe('');
    }
  });

  it('登录页是裸页：不渲染导航与仪表轨', async () => {
    const { w } = await mountApp(1400, '/login');
    expect(w.find('.side-nav').exists()).toBe(false);
    expect(w.find('.right-rail').exists()).toBe(false);
  });

  it('点击 PC 图标条可切页', async () => {
    const { w, router } = await mountApp(1400);
    await w.findAll('.side-nav .tab')[2].trigger('click');
    await flushPromises();
    expect(router.currentRoute.value.name).toBe('files');
  });
});
