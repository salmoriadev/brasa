# Calibração em Linux, 29/12/2026

Perfis dos quatro serviços de calibração, 3 coletas de cada, em contêineres com 2 CPUs. O método foi escrito antes, em [`calibracao.md`](../../calibracao.md). Condições em `conditions.txt`; Mac na tomada, com 16% de bateria.

```
DOCKER_CONTEXT=colima-brasa examples/collect-linux.sh docs/results/2026-12-29-calibration
```

| Regra | Com o defeito | Sem o defeito | Conta | Antes | Agora |
|---|---|---|---|---|---|
| `gc-pressure` | menor: 26,44% | maior: 8,72% | √(8,72 × 26,44) = 15,2% | 10% | **15%** |
| `regex-hot` | 57,2% a 60,2% | 0 | 16 ÷ 860 = 1,86% | 5% | **2%** |
| `concat-loop` | 74,6% a 76,3% | 0 | 16 ÷ 860 = 1,86% | 5% | **2%** |

Com os limites novos, as 12 coletas dão o resultado esperado (`TestDefaultThresholdsOnCalibrationProfiles`). Isso **não é uma nota**: são os mesmos perfis de onde os limites saíram. Parcelas em `shares.txt`, feitas por `shares.go.txt`.

## O que se aprendeu

- As parcelas são bem maiores que no macOS: a do regex no `address-intake` foi de 22,6% para 57% a 60%. A do coletor de lixo no serviço saudável também subiu, de 3,0% para até 8,7%.
- **Risco dos 2%:** código correto que concatena textos curtos em um laço pode passar desse limite. Os serviços de calibração não têm esse caso. No macOS, o `tariffs` da primeira avaliação, que é limpo, teve 2,64%. O limite ficou como a conta mandou, e a próxima avaliação dirá se ele causa alarme falso.
