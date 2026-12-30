<a id="ru"></a>

**Русский** · [English](#eng)

# Оптический режим: камера и печатные мишени

Технические подробности оптического тракта — от пикселей до углов установки
колёс. Как пользоваться — в программе: «Замер → Камера и мишени» и раздел
«Инструкция».

**Работает весь тракт: снимок → углы установки колёс.**

- **детектор шахматной мишени.** Угол доски — это седловая точка яркости, и
  отклик берётся точно, без подгоняемых коэффициентов:
  `R = I_xy² − I_xx·I_yy`, то есть определитель гессиана со знаком минус,
  положительный ровно там, где поверхность яркости седловая. Субпиксельное
  положение — из аналитического решения седла квадратичной поверхности,
  подогнанной по окрестности. **Точность 0,025–0,04 пикс**;
- **отсев ложных откликов.** По периметру доски клетки граничат с фоном и
  образуют T-стыки — они тоже седловые, лежат снаружи всех настоящих углов и
  портят выпуклую оболочку, по которой ищется сетка. Отсекаются точным
  признаком: вокруг настоящего X-стыка яркость по кольцу меняет знак **ровно
  4 раза**, вокруг T-стыка — 2. Порогов подбирать не нужно;
- **разрешение поворота на 180°.** Шахматная доска выглядит одинаково вверх
  ногами, и геометрия здесь бессильна — но при повороте чёрные клетки меняются
  местами с белыми, если сумма сторон доски нечётна. Поэтому доски с чётной
  суммой (8×6, 9×5) программа **отвергает**: они неоднозначны принципиально, а
  детектор, который «угадывал» бы ориентацию, ронял бы позу между кадрами и
  разрушал компенсацию биения;
- модель камеры: пинхол + дисторсия Брауна–Конради. Дисторсия здесь важнее, чем
  обычно: колёса стоят у краёв кадра, а радиальная дисторсия растёт как
  четвёртая и шестая степень радиуса;
- решение PnP для плоской мишени: DLT-гомография с нормализацией Хартли,
  разложение на поворот и перенос, уточнение по методу Левенберга–Марквардта на
  настоящей ошибке перепроецирования в пикселях. На чистых данных
  восстанавливает позу с точностью 10⁻⁶ градуса;
- **обнаружение неоднозначности плоской мишени** — см. ниже;
- восстановление оси вращения колеса из последовательности поз мишени
  (компенсация биения, `geom.FitRotationAxis`);
- восстановление оси поворота методом конуса (`measure.SteeringAxisFromSweep`):
  ось вращения колеса при повороте описывает конус, ось конуса и есть ось
  поворота. Нечувствителен к прокручиванию колеса на кругах и не требует знать
  угол поворота;
- система координат автомобиля, инвариантная к положению оборудования.

Сквозной тест `TestImageToCamber` проверяет всё это разом, **от нарисованных
пикселей до угла колеса, без единого подставленного вручную числа**. Мишень
**намеренно закреплена криво — на 2,5°**, что хуже любого реального зажима и в
несколько раз больше всего допуска на развал. Колесо проворачивают, каждое
положение рендерится как снимок через модель камеры с шумом сенсора,
распознаётся, решается на позу — и по последовательности восстанавливается ось
вращения колеса:

```
детектор: разброс по сетке до 0,113 пикс; PnP: невязка до 0,070 пикс
ось восстановлена с ошибкой 0,0073°
развал -1,3428° (задано -1,35°), схождение 0,2194° (задано 0,22°)
```

Ошибка крепления исчезает полностью — потому что ось, **вокруг** которой
вращается мишень, есть ось колеса при любом угле её посадки. Это и означает,
что зажимы можно делать в гараже из подручного, не выдерживая точности.

### Калибровка камеры

Своя, по методу Чжана — OpenCV не нужен:

```bash
wheelalign calibrate ./снимки-мишени
```

Каждый снимок даёт гомографию плоскости доски в кадр. Так как доска плоская,
`H = λ·K·[r₁ r₂ t]`, а первые два столбца матрицы поворота ортонормированы —
и эти два факта дают по два линейных ограничения на `B = K⁻ᵀK⁻¹`. Трёх снимков
уже достаточно, дальше `K` извлекается в замкнутой форме, а всё вместе
уточняется по настоящей ошибке перепроецирования, уже с дисторсией.

На синтетике без шума восстанавливает камеру **точно** — все пять коэффициентов
дисторсии и обе фокусные. На снимках 8 бит с шумом: fx 980,4 при истинных 980,
k1 −0,205 при −0,21, СКО 0,043 пикс.

**Предупреждения тут важнее цифр.** Калибровка проваливается тихо: серия
снимков, сделанных все «в лоб» или все в середине кадра, даёт отличную невязку
и коэффициенты дисторсии, которые никакими данными не подкреплены — а
проявится это как раз у краёв кадра, где стоят колёса. Поэтому программа меряет
не только невязку, но и **разброс наклона мишени** и **покрытие кадра**, и прямо
говорит, что переснять.

### Поиск сетки наращиванием от затравки

Сложить найденные углы в сетку — отдельная задача, и решается она не поиском по
выпуклой оболочке (наибольший вписанный четырёхугольник как контур доски), а
наращиванием. Разница принципиальная: оболочка спрашивает «какие четыре точки —
углы доски?» и ошибается, стоит сквозь фильтры пройти паре лишних точек — контур
доски перестаёт быть наибольшим четырёхугольником, и подбор порогов тут не
помогает, потому что неверна сама посылка.

Наращивание задаёт локальный вопрос. Берём два соседних угла; следующий по ряду
лежит там, где велит решётка, а его положение предсказуемо по уже найденным
соседям — по правилу параллелограмма (три угла клетки задают четвёртый точно при
любом аффинном преобразовании, а проекция аффинна с точностью до первого порядка
на масштабе одной клетки). Привязываемся к ближайшему реальному углу, повторяем.
Мусор просто никогда не достигается: он ни к чему в решётке не примыкает, и его
количество в кадре перестаёт иметь значение.

Если наращивание перехлестнёт через внутренние углы на T-стыки периметра (они
лежат ровно на продолжении решётки), выросшая сетка оказывается на ряд-другой
больше — тогда внутренние углы доски это окно cols×rows внутри неё, и проверяются
все такие окна. На синтетике с полным периметром из 84 точек это даёт 20
окон-кандидатов, из которых разбор ориентации ниже выбирает единственно верное.

Результат: серия из 8 снимков с наклоном до 43° распознаётся **вся**, включая
кадры с рассыпанным вокруг мусором.

**О неоднозначности плоской мишени.** Плоская мишень допускает второе решение,
зеркальное относительно линии взгляда. Ошибка в выборе даёт ошибку развала вдвое
больше наклона мишени — классический тихий отказ всех систем с плоскими метками.
Программа считает оба решения и сравнивает:

| Условия | Основное | Альтернатива | Вердикт |
|---|---|---|---|
| Мишень на 9 м, наклон 30° | 0,333 пикс | 0,339 пикс | **неоднозначно** |
| Та же мишень на 1,2 м | 0,332 пикс | 5,974 пикс | однозначно |

Различить решения позволяет только перспективное искажение, а оно исчезает,
когда мишень мелкая в кадре. Поэтому программа не «выбирает получше», а прямо
говорит: подойдите ближе или возьмите мишень крупнее.

**Про железо.** Пассивные мишени на колёсах и камера. Мишень — шахматная доска
на жёстком листе; печатает её сама программа, каждая колёсная мишень умещается на
одном листе A4. Размер доски считают по внутренним углам, где сходятся четыре
клетки: мишень 9×6 — это 10×7 клеток. Квадратные доски программа отвергает: у них
симметрия 90°, из-за которой развал можно принять за схождение. Крепление к диску
— самодельный зацеп за края обода; точность крепления, как показано выше,
значения не имеет.

## Связывание четырёх колёс

Развал одной камерой меряется по одному колесу и системы координат автомобиля не
требует. Схождение и угол тяги — требуют: это отношения **между** колёсами, а
значит все четыре надо выразить в одной неподвижной системе.

Решение — **напольная реперная мишень**, попадающая в кадр вместе с колёсной.
Тогда каждый кадр даёт позу колеса не относительно камеры, а относительно пола:

```
T_реп→колесо = (T_кам→реп)⁻¹ · T_кам→колесо
```

Камера сокращается — её можно свободно переносить между кадрами и между колёсами.
А поскольку реперная мишень лежит на полу, её плоскость и есть плоскость дороги:
вертикаль берётся прямо из неё, а высота центра колеса над ней — это
**измеренный**, а не предполагаемый радиус качения.

Одну напольную мишень не видно от всех четырёх колёс — мешает сам автомобиль.
Поэтому мишеней несколько (например, спереди и сзади), а связываются они
**связующим кадром**, где видно сразу две: их взаимная поза получается делением
одной на другую, камера снова сокращается. Из таких связей строится граф, обход
которого приводит все мишени, а с ними и все колёса, в одну систему. Камере
никогда не нужно видеть всё сразу — именно это делает полный оптический
сход-развал возможным с одним телефоном.

Проверено сквозным тестом на отрендеренной сцене: автомобиль, две напольные
мишени, один связующий кадр, все мишени на колёсах закреплены криво и по-разному
(2,5° / 1,4° / 3,1° / 0,8°):

```
схождение  восстановлено с ошибкой до 0,017°
развал                              до 0,033°
угол тяги  0,090° при заданном 0,080°
радиус качения измерен как высота центра колеса над плоскостью пола
```

Мишени должны различаться по размеру — две одинаковые в кадре неразличимы.
Детектор ищет их от большей к меньшей, снимая найденные углы с доски: меньшая
сетка укладывается внутрь большей (8×5 — это часть 9×6), поэтому обратный порядок
мог бы «найти» маленькую мишень на куске большой.

**Связующих кадров лучше два-три.** Две мишени на полу издалека и почти с ребра —
самое слабое измерение во всей цепочке, поэтому оценки со всех таких кадров
усредняются.

**Одна ось или прицеп.** Двум колёсам хватает одной мишени на полу, посередине, и
связывать нечего. Развал каждого колеса отсчитывается от пола, сумма схождения —
угол между двумя колёсами; ни тому, ни другому остальная машина не нужна. А вот
схождение каждого колеса по отдельности из двух колёс не узнать: ступица,
сдвинутая назад на несколько миллиметров, поворачивает линию поперёк оси, — и
программа его не выдумывает.

**Какими должны быть мишени на полу.** Большие, 7 × 6 и 6 × 5 с клеткой 100 мм, на
обычном принтере занимают 49 листов A4. С клеткой 60 мм — 12. Что при этом
теряется, посчитано на модели: 60 прогонов, видеокадр 1280×720 с шумом 0,1 пикс,
по пять кадров на колесо с проворотом на 80°, три связующих кадра; в таблице —
среднеквадратичная ошибка.

| Клетка на полу | Листов A4 | Развал | Схождение колеса | Сумма оси | Угол тяги |
|---|---|---|---|---|---|
| 100 мм | 49 | 0,08° | 0,09° | 0,11° | 0,05° |
| 60 мм | 12 | 0,08° | 0,10° | 0,12° | 0,07° |
| 38 и 44 мм | 8 | 0,10° | 0,12° | 0,13° | 0,09° |

Ошибку задаёт в основном мишень на колесе, она меньше и ближе. Предел ставит не
точность, а детектор: в видеокадре с 3,5 м, откуда снимают связующий кадр, клетку
50 мм он уже не разбирает, а 60 мм находит. Поэтому программа предлагает два
набора: 100 мм для типографии и 60 мм для домашнего принтера.

В интерфейсе это «Замер → Камера и мишени → Полный замер»: связующие снимки и по
4–6 кадров на колесо. Результат — обычный протокол со схемой, таблицей и порядком
регулировки, потому что оптический замер выдаёт ровно тот же `align.Result`, что
и замер по струне: способ измерения до слоя отчёта не доходит.

## Замер по фотографиям: что программа проверяет сама

- **Каким концом вверх держали телефон.** Телефон пишет в файл пиксели так, как
  стоит матрица, а рядом — отметку EXIF, как повернуть снимок для просмотра.
  Телефон, повёрнутый на 180°, даёт те же пиксели вверх ногами; если отметку не
  прочесть, развал −1,10° превращается в +1,16°, и ничто на это не указывает.
  Программа берёт из отметки направление вниз, а сами пиксели не поворачивает:
  калибровка камеры относится к ним. Если телефон повернули посреди серии или
  развал вышел больше 12°, она об этом скажет. Тест `TestPhotoHeldEitherWay`
  проверяет все четыре положения.
- **Размер снимка.** Другое увеличение, другой объектив того же телефона,
  мессенджер, уменьшивший картинку, — и пиксель значит уже не то. Снимок, размер
  которого не совпадает с калибровкой, к расчёту не допускается.
- **Формат.** Нужен JPEG или PNG. Про HEIC с iPhone программа скажет прямо и
  подскажет, где это переключить. Снимки больше 30 мегапикселей не нужны:
  мишень на них видна не лучше, чем на 12. Снимки распаковываются по одному, так
  что серия не занимает всю память старого ноутбука.
- **Какая мишень на колесе.** У каждого колеса своя, та, что напечатала программа;
  другую можно выбрать прямо у снимков.

Размеры мишеней и калибровка камеры хранятся в каталоге данных программы:
`targets.json`, `photo-camera.json` и `cameras/` для камер живого режима. Файл
`camera.json` нужен, только чтобы перенести калибровку на другой компьютер.

## Живой режим: телефон как камера

Серия снимков отвечает на вопрос «где ось колеса» один раз. Для регулировки
ответ нужен несколько раз в секунду, пока крутится тяга, — и задача делится
надвое, как на коммерческом 3D-стенде:

1. **Компенсация биения — один раз на установку мишени.** Колесо проворачивают,
   ось вращения находят, но хранят её **в системе координат самой мишени**
   (`vision.ClampCalibration`). Мишень зажата на ободе жёстко, поэтому то, как
   ось стоит относительно мишени, — свойство этой установки и не меняется, пока
   зажим не переставили.
2. **Живые кадры.** Дальше хватает одного кадра: поза мишени переносит
   запомненную ось в мир. Никакой серии, никакого проворота — кадр, ось, углы.

Напольная мишень в том же кадре, как и при съёмке серией, делает камеру
неважной: положение колеса относится к полу, и телефон на штативе можно задеть —
показания не сдвинутся.

**Калибровка — по видеокадрам, не по фото.** Приложение «Камера» на телефоне
кадрирует и масштабирует снимок иначе, чем видеопоток, который отдаёт браузер,
поэтому калибровка по фотографиям к видео не подходит. Телефон шлёт кадры, пока
человек показывает мишень под разными углами; кадр засчитывается, только если
ни один предыдущий не был в той же части изображения с похожим наклоном (±7°).
Калибровка запоминается для телефона и действует только для того размера кадра,
при котором сделана: повёрнутый вертикально телефон даёт кадр другой формы, и
программа об этом говорит, а не считает с чужими параметрами.

**Связь напольных мишеней усредняется.** Кадр, где видны обе мишени на полу,
издалека и почти с ребра, — самое слабое измерение во всей цепочке, и ошибка его
поворота поворачивает схождение обоих передних колёс на одну и ту же величину с
разными знаками. Поэтому каждый такой кадр добавляется в среднее (до 30).

**Скорость.** Распознавание двух мишеней в кадре 1280×720 занимало 1,15 с —
почти всё время уходило на рост решётки: для каждой клетки фронта перебирались
все найденные точки, и так от каждой затравки. Сетка-индекс для поиска
ближайшей точки и пропуск затравок, уже лежащих в найденной решётке, дали
**0,2 с на кадр** — 3–4 обновления в секунду вместе с передачей по Wi-Fi.
Результаты распознавания при этом не изменились: все тесты детектора прежние.

**Своя мишень на каждом колесе.** По умолчанию на колёсах четыре разные доски
(в углах × углах × клетке): переднее левое 11 × 4 × 22 мм, переднее правое
10 × 5 × 24 мм, заднее левое 9 × 6 × 24 мм, заднее правое 8 × 7 × 21 мм; на
полу — 7 × 6 и 6 × 5 по 100 мм. Размеры подобраны так, что ни одна решётка
углов не помещается в другую ни в каком повороте: иначе детектор, увидевший
часть большой доски, принял бы её за меньшую. Тогда размер найденной решётки
однозначно называет колесо — на телефоне его не выбирают, программа узнаёт
колесо сама и пишет, какое видит. Можно вернуться к одной доске на все колёса,
тогда колесо выбирают на телефоне; набор, где одна доска помещается в другую
или напольная совпадает с колёсной, программа сохранить не даст.

**Кастер камерой.** Передние колёса на поворотных кругах, педаль тормоза
зажата упором. Пока руль поворачивают на 15–20° в одну сторону и в другую,
мишень на колесе поворачивается вокруг оси поворота колеса — эту ось и находят
как ось жёсткого вращения по позам мишени (`geom.FitRotationAxis`). Её наклон
вперёд-назад от вертикали — кастер, вбок — поперечный наклон оси (SAI);
направление «вперёд» берётся из оси колеса в положении «прямо», довёрнутой на
измеренное схождение. Сначала пробовали вписывать конус, который описывает ось
колеса: при повороте на ±20° поперечный наклон из него получался с ошибкой
больше 3°, а жёсткое вращение даёт десятые доли градуса. Тормоз обязателен:
если колесо ещё и провернётся вокруг своей оси, точки перестают ложиться на
одно вращение, и при разбросе больше 5 мм программа об этом предупреждает.
Кастер и SAI уходят на экран регулировки, как от телефона на колесе.

**Печать мишеней.** Программа сама делает PDF: мишени колёс или напольные, на
A4, A3, Letter или одним листом по размеру мишени — для типографии или
плоттера. Мишень, которая не помещается на лист, режется на части по краям
клеток, с метками обреза: листы складывают встык, и узор продолжается. Внизу
каждого листа — линейка 100 мм: если принтер масштабирует, это видно сразу, а
настоящий размер клетки вписывают в программу. Для напольной мишени 7 × 6 по
100 мм на A4 выходит 28 листов, поэтому её проще заказать одним листом. Тест
`TestPrintedTargetIsReadable` растрирует нарисованную в PDF доску и находит её
тем же детектором, что и кадры с камеры.

Сквозной тест `TestLiveCamera` проходит весь путь через HTTP так же, как телефон,
с разными мишенями на колёсах и без указания колеса: биение каждого из четырёх
колёс (мишени перекошены на 0,7–2,8°), три связующих кадра, по кадру на колесо,
поворот тяги переднего левого колеса на 0,30°, затем кастер — поворот руля от
−21° до +15°:

```
развал: ошибка до 0,02°; схождение: ошибка до 0,05°
схождение переднего левого +0,146° → +0,486° при повороте на 0,30°
кастер +3,14° (истинный +3,10°), поперечный наклон оси 12,62° (истинный 12,50°)
калибровка по 15 видеокадрам: СКО 0,07 пикс, фокус в пределах 2 %
```

В интерфейсе: «Замер → Камера и мишени → Живой режим» (печать мишеней — на вкладке
«Мишени»), на телефоне — кнопка «Телефон как камера», режимы «Калибровка камеры», «Биение»,
«Замер» и «Кастер камерой».

---
---

<a id="eng"></a>

[Русский](#ru) · **English**

# The optical mode: a camera and printed targets

The technical details of the optical pipeline — from pixels to wheel alignment
angles. How to use it is in the program: “Measurement → Camera and targets” and
the “Guide”.

**The whole pipeline works: photo → wheel alignment angles.**

- **chessboard detector.** A board corner is a saddle point of brightness, and
  the response is taken exactly, with no tuned coefficients:
  `R = I_xy² − I_xx·I_yy`, the negated determinant of the Hessian, positive
  exactly where the brightness surface is a saddle. The sub-pixel position comes
  from the analytic saddle of a quadratic surface fitted to the neighbourhood.
  **Accuracy 0.025–0.04 px**;
- **rejecting false responses.** Along the board's edge the squares meet the
  background and form T-junctions — they are saddles too, lie outside all the
  real corners and spoil the convex hull used to find the grid. They are removed
  by an exact test: around a real X-junction the brightness along a ring changes
  sign **exactly 4 times**, around a T-junction — 2. No thresholds to tune;
- **resolving the 180° turn.** A chessboard looks the same upside down, and
  geometry is powerless here — but on turning, the black squares swap with the
  white ones if the sum of the board's sides is odd. So boards with an even sum
  (8×6, 9×5) are **rejected**: they are ambiguous in principle, and a detector
  that “guessed” the orientation would flip the pose between frames and destroy
  the runout compensation;
- camera model: pinhole + Brown–Conrady distortion. Distortion matters more than
  usual here: the wheels sit at the edges of the frame, and radial distortion
  grows with the fourth and sixth power of the radius;
- PnP for a planar target: a DLT homography with Hartley normalisation,
  decomposition into rotation and translation, refinement by Levenberg–Marquardt
  on the true reprojection error in pixels. On clean data it recovers the pose to
  10⁻⁶ degree;
- **detecting planar-target ambiguity** — see below;
- recovering the wheel's axis of rotation from a sequence of target poses
  (runout compensation, `geom.FitRotationAxis`);
- recovering the steering axis by the cone method
  (`measure.SteeringAxisFromSweep`): while steering, the wheel's axis of rotation
  sweeps a cone, and the cone's axis is the steering axis. Insensitive to the
  wheel rolling on the turn plates, and needs no steer angle;
- a vehicle coordinate system independent of where the equipment stands.

The end-to-end test `TestImageToCamber` checks all of this at once, **from
rendered pixels to the wheel angle, without a single hand-inserted number**. The
target is **deliberately mounted crooked — by 2.5°**, worse than any real clamp
and several times the whole camber tolerance. The wheel is turned, each position
is rendered as a photo through the camera model with sensor noise, detected,
solved for pose — and the wheel's axis of rotation is recovered from the
sequence:

```
detector: grid scatter up to 0.113 px; PnP: residual up to 0.070 px
axis recovered with an error of 0.0073°
camber -1.3428° (set -1.35°), toe 0.2194° (set 0.22°)
```

The mounting error vanishes completely — because the axis **around** which the
target rotates is the wheel's axis whatever the angle it sits at. That is why the
clamps can be made in a garage from whatever is at hand, with no precision.

### Camera calibration

Our own, by Zhang's method — no OpenCV needed:

```bash
wheelalign calibrate ./target-photos
```

Every photo gives a homography from the board plane to the image. Since the
board is flat, `H = λ·K·[r₁ r₂ t]`, and the first two columns of the rotation
matrix are orthonormal — these two facts give two linear constraints each on
`B = K⁻ᵀK⁻¹`. Three photos are already enough; `K` is then extracted in closed
form, and everything is refined together on the true reprojection error, now
with distortion.

On noise-free synthetic data it recovers the camera **exactly** — all five
distortion coefficients and both focal lengths. On 8-bit noisy images: fx 980.4
against a true 980, k1 −0.205 against −0.21, RMS 0.043 px.

**The warnings matter more than the numbers here.** A calibration fails
silently: a series of photos all taken head-on or all in the middle of the frame
gives an excellent residual and distortion coefficients that no data supports —
and it shows exactly at the frame edges, where the wheels are. So the program
measures not only the residual but also the **spread of target tilt** and
**frame coverage**, and says plainly what to retake.

### Finding the grid by growing it from a seed

Putting the detected corners into a grid is a problem of its own, and it is
solved not by a convex-hull search (the largest inscribed quadrilateral as the
board outline) but by growing. The difference is fundamental: the hull asks
“which four points are the board's corners?” and goes wrong as soon as a couple
of stray points pass the filters — the board outline stops being the largest
quadrilateral, and tuning thresholds does not help, because the premise itself
is wrong.

Growing asks a local question. Take two neighbouring corners; the next one along
the row lies where the lattice says, and its position is predicted from the
corners already found — by the parallelogram rule (three corners of a square fix
the fourth exactly under any affine map, and a projection is affine to first
order at the scale of one square). Snap to the nearest real corner, repeat.
Clutter is simply never reached: it is attached to nothing in the lattice, and
how much of it there is in the frame stops mattering.

If growing overshoots the inner corners onto the edge T-junctions (they lie
exactly on the continuation of the lattice), the grown grid is a row or two
larger — the board's inner corners are then a cols×rows window inside it, and
every such window is checked. On synthetic data with the full edge of 84 points
this gives 20 candidate windows, of which the orientation check below picks the
only right one.

Result: a series of 8 photos tilted up to 43° is detected **completely**,
including frames with clutter scattered around.

**About planar-target ambiguity.** A planar target admits a second solution,
mirrored about the line of sight. Picking the wrong one gives a camber error of
twice the target's tilt — the classic silent failure of every system with planar
markers. The program computes both solutions and compares:

| Conditions | Primary | Alternative | Verdict |
|---|---|---|---|
| Target at 9 m, tilted 30° | 0.333 px | 0.339 px | **ambiguous** |
| The same target at 1.2 m | 0.332 px | 5.974 px | unambiguous |

Only perspective distortion tells the solutions apart, and it disappears when the
target is small in the frame. So the program does not “pick the better one”; it
says plainly: come closer or use a bigger target.

**About the hardware.** Passive targets on the wheels and a camera. A target is a
chessboard on a rigid sheet; the program prints it itself, and each wheel target
fits on one sheet of A4. The size of a board is counted in inner corners, where
four squares meet: a 9×6 target has 10×7 squares. Square boards are rejected:
their 90° symmetry could make camber be taken for toe. The mount to the rim is a
home-made hook over the rim edges; the mounting accuracy, as shown above, does not
matter.

## Linking the four wheels

Camber is measured wheel by wheel with one camera and needs no vehicle coordinate
system. Toe and the thrust angle do: they are relations **between** wheels, so
all four must be expressed in one fixed frame.

The solution is a **floor reference target** in the frame together with the wheel
target. Every frame then gives the wheel's pose not relative to the camera but
relative to the floor:

```
T_ref→wheel = (T_cam→ref)⁻¹ · T_cam→wheel
```

The camera cancels out — it can be moved freely between frames and between
wheels. And since the reference target lies on the floor, its plane is the road
plane: the vertical comes straight from it, and the height of the wheel centre
above it is the **measured**, not assumed, rolling radius.

One floor target cannot be seen from all four wheels — the car itself is in the
way. So there are several targets (for example front and rear), linked by a
**linking frame** that shows two at once: their relative pose is one divided by
the other, and the camera cancels again. The links form a graph whose traversal
brings all targets, and with them all wheels, into one frame. The camera never
has to see everything at once — which is what makes a full optical alignment
possible with a single phone.

Tested end to end on a rendered scene: a car, two floor targets, one linking
frame, all wheel targets mounted crooked and differently (2.5° / 1.4° / 3.1° /
0.8°):

```
toe          recovered with an error of up to 0.017°
camber                                   up to 0.033°
thrust angle 0.090° against a set 0.080°
rolling radius measured as the wheel centre's height above the floor plane
```

The targets must differ in size — two identical ones are indistinguishable in a
frame. The detector looks for them from the larger to the smaller, removing the
corners found from the board: a smaller grid fits inside a larger one (8×5 is
part of 9×6), so the reverse order could “find” the small target on a piece of
the large one.

**Two or three linking frames are better than one.** Two floor targets far away
and nearly edge-on are the weakest measurement in the whole chain, so the
estimates from all such frames are averaged.

**One axle, or a trailer.** Two wheels need one floor target, in the middle, and
there is nothing to link. The camber of each wheel is taken from the floor, and
total toe is the angle between the two wheels; neither needs the rest of the car.
The toe of each wheel on its own, however, cannot be told from two wheels: a hub
set back a few millimetres turns the line across the axle, so the program does not
make that figure up.

**What the floor targets should be.** The large ones, 7 × 6 and 6 × 5 with 100 mm
squares, take 49 sheets of A4 on an ordinary printer. With 60 mm squares it is 12.
What that costs was worked out on a model: 60 runs, a 1280×720 video frame with
0.1 px of noise, five frames per wheel over an 80° turn, three linking frames; the
table gives the root-mean-square error.

| Floor square | A4 sheets | Camber | Toe of a wheel | Axle total | Thrust angle |
|---|---|---|---|---|---|
| 100 mm | 49 | 0.08° | 0.09° | 0.11° | 0.05° |
| 60 mm | 12 | 0.08° | 0.10° | 0.12° | 0.07° |
| 38 and 44 mm | 8 | 0.10° | 0.12° | 0.13° | 0.09° |

Most of the error comes from the wheel target, which is smaller and closer. The
limit is set not by accuracy but by the detector: in a video frame from 3.5 m,
where the linking frame is taken, it can no longer make out 50 mm squares, but it
finds 60 mm ones. So the program offers two sets: 100 mm for a print shop and
60 mm for a home printer.

In the interface this is “Measurement → Camera and targets → Full measurement”:
the linking photos and 4–6 frames per wheel. The result is the usual report with
the diagram, the table and the adjustment order, because an optical measurement
yields exactly the same `align.Result` as a string measurement: the measuring
method never reaches the report layer.

## Measuring from photographs: what the program checks itself

- **Which way up the phone was held.** A phone writes the pixels as its sensor is
  mounted, and beside them an EXIF note of how to turn the picture for looking at.
  A phone turned by 180° gives the same pixels upside down; if the note is not
  read, a camber of −1.10° becomes +1.16°, and nothing gives it away. The program
  takes the direction of down from the note and leaves the pixels as they are:
  they are what the camera calibration is about. If the phone was turned in the
  middle of a series, or camber comes out beyond 12°, it says so. The test
  `TestPhotoHeldEitherWay` checks all four positions.
- **The size of the photo.** Another zoom step, another lens of the same phone, a
  messenger that shrank the picture — and a pixel no longer means the same. A photo
  whose size does not match the calibration is not used.
- **The format.** JPEG or PNG is needed. HEIC from an iPhone is named as such, with
  advice on where to switch it. Photos beyond 30 megapixels are of no use: a target
  is no clearer in them than in 12. Photos are unpacked one at a time, so a series
  does not fill the memory of an old laptop.
- **Which target is on the wheel.** Each wheel has its own, the one the program
  printed; another can be picked right beside the photos.

The target sizes and the camera calibration are kept in the program's data
directory: `targets.json`, `photo-camera.json`, and `cameras/` for the live mode
cameras. The file `camera.json` is only needed to move a calibration to another
computer.

## Live mode: the phone as a camera

A photo series answers "where is the wheel's axis?" once. Adjusting needs the
answer several times a second while a tie rod is turned, and that splits the
problem in two, as on a commercial 3D aligner:

1. **Runout compensation — once per clamping.** The wheel is turned and its axis
   of rotation found, but kept **in the target's own frame**
   (`vision.ClampCalibration`). The target is clamped rigidly to the rim, so
   where the axis sits relative to it is a property of that clamping and does not
   change until the clamp is moved.
2. **Live frames.** From then on one frame is enough: the target's pose carries
   the stored axis into the world. No series, no turning — one frame, one axis,
   the angles.

The floor target in the same frame makes the camera irrelevant, as with a photo
series: the wheel is referred to the floor, so the phone on its tripod may be
nudged without the reading moving.

**Calibration from video frames, not photos.** A phone's camera app crops and
scales pictures differently from the video stream a browser gets, so a
calibration from photos does not fit the video. The phone streams frames while
the person shows it the target at varied angles; a frame counts only if no
earlier one had the target in the same part of the picture at a similar tilt
(±7°). The calibration is kept per phone and applies only to the frame size it
was made at: a phone turned upright gives a differently shaped frame, and the
program says so rather than measuring with the wrong parameters.

**The floor-target link is averaged.** A frame showing both floor targets, far
away and nearly edge-on, is the weakest measurement in the whole chain, and its
rotation error turns the toe of both front wheels by the same amount with
opposite signs. So every such frame is added to an average (up to 30).

**Speed.** Detecting two targets in a 1280×720 frame used to take 1.15 s — nearly
all of it growing the lattice, where every frontier cell scanned every detected
point, from every seed. A grid index for the nearest-point query and skipping
seeds already inside a found lattice brought it to **0.2 s per frame** — 3–4
updates a second including the Wi-Fi transfer. Detection results did not change:
the detector's tests are the same as before.

**Its own target on every wheel.** By default the wheels carry four different
boards (corners × corners × square): front left 11 × 4 × 22 mm, front right
10 × 5 × 24 mm, rear left 9 × 6 × 24 mm, rear right 8 × 7 × 21 mm; on the floor,
7 × 6 and 6 × 5 at 100 mm. The sizes are chosen so that no corner lattice fits
inside another in any orientation: otherwise the detector, seeing part of a big
board, could take it for a smaller one. The size of the lattice found then names
the wheel — nobody chooses it on the phone; the program recognises the wheel and
says which one it sees. One board on all wheels is still possible, and then the
wheel is chosen on the phone; a set where one board fits inside another, or a
floor target equals a wheel target, is refused.

**Caster by camera.** Front wheels on turn plates, the brake pedal held down with
a prop. While the steering is turned 15–20° one way and the other, the wheel
target turns about the wheel's steering axis — and that axis is found as the axis
of a rigid rotation of the target poses (`geom.FitRotationAxis`). Its fore-aft
tilt from vertical is caster, its sideways tilt steering axis inclination (SAI);
"forward" is the wheel's axis in the straight-ahead position turned by the
measured toe. Fitting the cone traced by the wheel's axis was tried first: over
±20° of steer it gave SAI more than 3° off, while the rigid rotation gives tenths
of a degree. The brake is essential: if the wheel also rolls about its own axis,
the points no longer fit one rotation, and the program warns when they scatter
by more than 5 mm. Caster and SAI go to the adjustment screen, just as from a
phone on the wheel.

**Printing the targets.** The program makes the PDF itself: wheel or floor
targets, on A4, A3, Letter or one sheet the size of the target — for a print shop
or a plotter. A target that does not fit a sheet is split along square edges,
with crop marks: the sheets are butted together and the pattern continues. Each
sheet has a 100 mm ruler at the bottom: if the printer scales, it shows at once,
and the real square size is entered in the program. The 7 × 6 floor target at
100 mm comes to 28 A4 sheets, so it is easier to order as one sheet. The test
`TestPrintedTargetIsReadable` rasterises the board drawn in the PDF and finds it
with the same detector as the camera frames.

The end-to-end test `TestLiveCamera` goes the whole way over HTTP, as a phone
does, with a different target on each wheel and no wheel named: runout
compensation for all four wheels (targets clamped 0.7–2.8° askew), three link
frames, one frame per wheel, the front-left tie rod turned by 0.30°, then caster
— steering from −21° to +15°:

```
camber: error up to 0.02°; toe: error up to 0.05°
front-left toe +0.146° → +0.486° for a 0.30° turn
caster +3.14° (true +3.10°), steering axis inclination 12.62° (true 12.50°)
calibration from 15 video frames: RMS 0.07 px, focal length within 2 %
```

In the interface: "Measurement → Camera and targets → Live mode" (the targets are
printed from the "Targets" tab); on the phone, the "Phone as a camera" button with the
"Camera calibration", "Runout", "Measure" and "Caster by camera" modes.
