import { mount } from 'svelte';
import Lab from './Lab.svelte';
import './lab.css';

function initialize() {
  const target = document.querySelector('#app')!;
  fetch('./cases.json')
    .then((r) => r.json())
    .then((photos) => mount(Lab, { target, props: { photos } }))
    .catch(() => (target.textContent = '本地样片未载入，请检查样片目录。'));
}
initialize();
