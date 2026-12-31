# Lite IME Notices

Lite IME source code is licensed under the MIT License (see LICENSE).
Third-party software notices are in THIRD_PARTY_NOTICES.txt.

## Third-Party Data & License Notices

This project's offline language model and dictionary assets incorporate or derive from the following third-party open-data sources:

1. **rime-wanxiang-data (`dicts/`)**
   - Source: https://github.com/amzxyz/rime-wanxiang-data
   - License: Creative Commons Attribution 4.0 International (CC BY 4.0) — https://creativecommons.org/licenses/by/4.0/
   - Modifications: Selected `.dict.yaml` dictionary files (base words, single characters, polyphone readings, abbreviations, place names, English/mixed entries) were tone-normalized, filtered, merged with statistical N-gram probabilities, and compiled into a flat binary `.lm` index.

2. **pinyin-data & phrase-pinyin-data**
   - Source: https://github.com/mozillazg/pinyin-data , https://github.com/mozillazg/phrase-pinyin-data
   - License: MIT

3. **jieba (`dict.txt`)**
   - Source: https://github.com/fxsjy/jieba
   - License: MIT

4. **OpenCC (`TSCharacters.txt`)**
   - Source: https://github.com/BYVoid/OpenCC
   - License: Apache-2.0

5. **Training Corpora**
   - LCCC (`silver/lccc` / `thu-coai/lccc`) — License: MIT
   - CLUECorpusSmall (`austenjs/ClueCorpusSmallDataset`) — License: MIT
   - TigerBot Zhihu 10k (`TigerResearch/tigerbot-zhihu-zh-10k`) — License: Apache-2.0
   - Zhihu-QA (`KrisTHL181/zhihu-qa`) — License: ODC-BY-1.0
