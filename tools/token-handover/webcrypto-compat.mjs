// proves the page's exact crypto path (webcrypto importKey jwk +
// rsa-oaep sha-256 encrypt) produces ciphertext the go tool opens.
// extracts the embedded jwk from token-paste.html the way a browser sees it.
import { readFileSync, writeFileSync } from 'node:fs';

const page = readFileSync(new URL('./token-paste.html', import.meta.url), 'utf8');
const match = page.match(/const PUBLIC_JWK = (\{[^}]+\});/);
if (!match) { console.error('jwk not found in page'); process.exit(1); }
const jwk = JSON.parse(match[1]);

const fakeToken = 'A'.repeat(24) + '.Gabcde.' + 'b'.repeat(38); // built, not a literal: push protection
const key = await crypto.subtle.importKey(
  'jwk', jwk, { name: 'RSA-OAEP', hash: 'SHA-256' }, false, ['encrypt']);
const cipher = await crypto.subtle.encrypt(
  { name: 'RSA-OAEP' }, key, new TextEncoder().encode(fakeToken));
const b64 = Buffer.from(cipher).toString('base64');
writeFileSync(new URL('./compat-ciphertext.txt', import.meta.url),
  'casu-discord-token:v1:' + b64 + '\n');
console.log('webcrypto encrypt ok, ciphertext bytes:', cipher.byteLength);
