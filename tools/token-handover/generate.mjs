// generate.mjs — mint (or reuse) the token-handover keypair and render
// token-paste.html with the public key embedded.
//
// private key: .secrets/discord-token-private.pem (mode 600, gitignored,
// never commit). public key + fingerprint go in the page; the page is
// safe to share/host — it can only encrypt, never decrypt.
// rotation: delete the private key, rerun, redistribute the page, and
// the fingerprint changes (that's the point of showing it).
import { generateKeyPairSync, createPrivateKey, createPublicKey, createHash } from 'node:crypto';
import { existsSync, readFileSync, writeFileSync, mkdirSync, chmodSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const secretsDir = join(here, '.secrets');
const keyPath = join(secretsDir, 'discord-token-private.pem');
mkdirSync(secretsDir, { recursive: true, mode: 0o700 });

let privateKey;
if (existsSync(keyPath)) {
  privateKey = createPrivateKey(readFileSync(keyPath, 'utf8'));
  console.log('reusing existing private key:', keyPath);
} else {
  ({ privateKey } = generateKeyPairSync('rsa', { modulusLength: 2048 }));
  writeFileSync(keyPath, privateKey.export({ type: 'pkcs8', format: 'pem' }), { mode: 0o600 });
  chmodSync(keyPath, 0o600);
  console.log('generated private key:', keyPath);
}

const publicKey = createPublicKey(privateKey);
const spki = publicKey.export({ type: 'spki', format: 'der' });
const fingerprint = createHash('sha256').update(spki).digest('hex')
  .replace(/(.{4})/g, '$1 ').trim();
const jwk = publicKey.export({ format: 'jwk' });
// only the fields webcrypto importKey needs
const publicJwk = { kty: jwk.kty, n: jwk.n, e: jwk.e, alg: 'RSA-OAEP-256', ext: true };

const template = readFileSync(join(here, 'token-paste.template.html'), 'utf8');
const page = template
  .replace('__PUBLIC_JWK__', JSON.stringify(publicJwk))
  .replaceAll('__FINGERPRINT__', fingerprint);
writeFileSync(join(here, 'token-paste.html'), page);
console.log('wrote token-paste.html');
console.log('fingerprint (sha256 of spki):', fingerprint);
