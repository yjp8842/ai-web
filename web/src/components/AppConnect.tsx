import type { Endpoint } from '../api/types'

/** How to use the deployed model from the application, after the steps of
 * the ETRI integration test (ai-app docs/test/etri-env-test-2026-11-18.md). */
export default function AppConnect({ modelEp, appEp, keyText }: { modelEp?: Endpoint; appEp?: Endpoint; keyText: string }) {
  if (!modelEp?.url) return <span className="cap">추론 서비스가 떠 있으면 연결 방법을 보여 줍니다.</span>
  const url = modelEp.url
  const model = modelEp.modelName || modelEp.modelId || '—'
  const embedding = (modelEp.modelTasks ?? []).some((t) => t.includes('embedding'))
  const ollama = modelEp.runtimeId === 'ollama'
  const app = appEp?.appName
  const appUrl = appEp?.url?.replace(/:80$/, '')
  const v = (s: string) => <code className="mono">{s}</code>

  if (app === 'dify') {
    return (
      <ol className="steps">
        <li>Dify 주소 {v(`${appUrl ?? '—'}/install`)}에서 관리자 계정을 만듭니다.</li>
        <li>플러그인에서 {v('langgenius/openai_api_compatible')}(OpenAI-API-compatible)을 설치합니다.</li>
        <li>
          모델 공급자 OpenAI-API-compatible에 모델을 추가합니다. 모델 유형 {v(embedding ? 'Text Embedding' : 'LLM')}, 모델 이름 {v(model)}, API endpoint {v(url)}, API Key {ollama ? '비워 둠' : keyText}.
        </li>
      </ol>
    )
  }
  if (app === 'open-webui') {
    return (
      <ol className="steps">
        <li>Open WebUI 주소 {v(appUrl ?? '—')}에 들어갑니다. 처음 가입하는 계정이 관리자가 됩니다.</li>
        <li>배포할 때 Ollama에 연결해 두었습니다. 모델 목록에 다음 모델이 보이면 바로 씁니다: {v(model)}</li>
      </ol>
    )
  }
  if (app === 'langflow') {
    return (
      <ol className="steps">
        <li>Langflow 주소 {v(appUrl ?? '—')}에 들어가 계정 {v('admin')}, 배포할 때 정한 비밀번호로 로그인합니다.</li>
        <li>
          OpenAI 모델 컴포넌트에서 API Base는 전역 변수 {v('MODEL_BASE_URL')}, API Key는 전역 변수 {v('MODEL_API_KEY')}를 고릅니다. 두 전역 변수는 배포할 때 등록해 두었습니다.
        </li>
        <li>모델 이름 칸: {v(model)}</li>
      </ol>
    )
  }
  const path = embedding ? '/embeddings' : '/chat/completions'
  const body = embedding ? `{"model": "${model}", "input": "..."}` : `{"model": "${model}", "messages": [{"role": "user", "content": "..."}]}`
  const auth = ollama ? '' : ` -H "Authorization: Bearer <API Key>"`
  return (
    <div className="steps">
      <span>응용 없이 Model API를 바로 부릅니다 (OpenAI 호환{ollama ? ', 키 없음' : `, API Key ${keyText}`}).</span>
      <pre className="mono code-line">{`curl ${url}${path}${auth} -H 'Content-Type: application/json' -d '${body}'`}</pre>
    </div>
  )
}
