#!/usr/bin/env zsh
# Open-domain bilingual enrichment: closes missing Turkish noun names on core
# percepts, grounds Turkish superordinate categories (kus, balik, memeli, meyve,
# arac, bina, insan, alet) over their existing members, unifies everyday action
# verbs back to back across English and Turkish, and teaches everyday defeasible
# denials in both tongues so capability questions answer accurately instead of
# guessing from sibling resemblance.
#
# Every caption below is copied byte for byte from an earlier scene, so no
# duplicate percepts or caption-head faults are introduced.
#
#   GOLEM=golem GAP=1 zsh open-domain-bilingual.zsh
set -u
GOLEM=${GOLEM:-golem}
GAP=${GAP:-1}
PAUSE=${PAUSE:-6}

log()   { print -r -- "$(date +%H:%M:%S) $*" }
fobs()  { local i; for i in 1 2 3; do $GOLEM observe --force vision "$1" >/dev/null 2>&1 && { sleep 0.15; return 0 }; sleep 1; done; return 0 }
sayw()  { local i; for i in 1 2 3; do $GOLEM tell "$1" >/dev/null 2>&1 && { sleep 0.15; return 0 }; sleep 1; done; return 0 }
saytr() { local i; for i in 1 2 3; do $GOLEM tell --lang tr "$1" >/dev/null 2>&1 && { sleep 0.15; return 0 }; sleep 1; done; return 0 }
nap()   { log "(nap: consolidate)"; $GOLEM sleep >/dev/null 2>&1; sleep "${BLOCKGAP:-6}" }

# Wait PAUSE (> attentionRecency) before switching percepts so Turkish names stay
# isolated on the single target concept.
name_tr() {
  local cap=$1 tr=$2 i
  sleep $PAUSE
  for i in 1 2 3 4; do fobs "$cap"; saytr "$tr"; done
}

# Say the member's own Turkish name on all three showings and the superordinate on
# the last two so the superordinate gathers a spread core without unseating basic names.
cat_tr() {
  local cap=$1 basic=$2 super=$3 i
  sleep $PAUSE
  fobs "$cap"; saytr "$basic"
  for i in 2 3; do fobs "$cap"; saytr "$basic"; saytr "$super"; done
}

# Warm the English relation and state the Turkish twin back to back with no sleep
# between so the Turkish verb binds onto the same relation node.
bi_fact() {
  local en=$1 tr=$2
  sayw "$en"; saytr "$tr"
  sleep $GAP
}

$GOLEM status >/dev/null 2>&1 || { log "daemon unreachable at $GOLEM"; exit 1 }
log "########## open-domain bilingual begins ##########"

# --- Missing Turkish basic names on existing percepts ------------------------
log "=== missing Turkish basic names ==="
name_tr "a round copper coin"        sikke
name_tr "a cluttered writing desk"   masa
name_tr "a tall striped lighthouse"  fener
name_tr "a white spinning windmill"  yeldeğirmeni
name_tr "a long stone bench"         bank
nap

# --- Turkish superordinate categories over existing members ------------------
log "=== Turkish categories: kuş, balık, memeli, meyve ==="
cat_tr "a large brown eagle"         kartal      kuş
cat_tr "a black cawing crow"         karga       kuş
cat_tr "a white farm duck"           ördek       kuş
cat_tr "a small brown sparrow"       serçe       kuş
cat_tr "a sharp-eyed russet hawk"    atmaca      kuş
cat_tr "a brown owl"                 baykuş      kuş
nap

cat_tr "a silver swimming salmon"    somon       balık
cat_tr "a small shiny sardine"       sardalya    balık
cat_tr "a ashen sleek shark"         köpekbalığı balık
cat_tr "a large blue tuna"           tonbalığı   balık
cat_tr "a large speckled cod"        morina      balık
nap

cat_tr "a small brown dog"           köpek       memeli
cat_tr "a small black cat"           kedi        memeli
cat_tr "a gray wolf"                 kurt        memeli
cat_tr "a small red fox"             tilki       memeli
cat_tr "a golden lion"               aslan       memeli
cat_tr "a large brown horse"         at          memeli
cat_tr "a large gray elephant"       fil         memeli
cat_tr "a large gray whale"          balina      memeli
nap

cat_tr "a round red apple"           elma        meyve
cat_tr "a yellow soft pear"          armut       meyve
cat_tr "a yellow curved banana"      muz         meyve
cat_tr "a purple round grape"        üzüm        meyve
cat_tr "a red juicy strawberry"      çilek       meyve
nap

log "=== Turkish categories: araç, bina, insan, alet ==="
cat_tr "a red racing car"            araba       araç
cat_tr "a big blue truck"            kamyon      araç
cat_tr "a long yellow bus"           otobüs      araç
cat_tr "a red two-wheeled bicycle"   bisiklet    araç
cat_tr "a huge steel ship"           gemi        araç
cat_tr "a large white plane"         uçak        araç
nap

cat_tr "a cozy red house"            ev          bina
cat_tr "a tall gray castle"          kale        bina
cat_tr "a grand royal palace"        saray       bina
cat_tr "an ancient columned temple"  tapınak     bina
cat_tr "an old white church"         kilise      bina
cat_tr "a domed blue mosque"         cami        bina
nap

cat_tr "a warm smiling mother"       anne        insan
cat_tr "a tall calm father"          baba        insan
cat_tr "a cheerful running boy"      oğlan       insan
cat_tr "a proud crowned king"        kral        insan
cat_tr "a calm careful doctor"       doktor      insan
cat_tr "a patient standing teacher"  öğretmen    insan
nap

cat_tr "a heavy steel hammer"        çekiç       alet
cat_tr "a broad iron axe"            balta       alet
cat_tr "a black cordless drill"      matkap      alet
cat_tr "a long wooden shovel"        kürek       alet
cat_tr "a long metal rake"           tırmık      alet
nap

# --- Everyday actions unified across English and Turkish ---------------------
log "=== everyday bilingual actions ==="
bi_fact "a bird flew"                "kuş uçtu"
bi_fact "an eagle flew"              "kartal uçtu"
bi_fact "a crow flew"                "karga uçtu"
bi_fact "a fish swam"                "balık yüzdü"
bi_fact "a whale swam"               "balina yüzdü"
bi_fact "a dolphin swam"             "yunus yüzdü"
bi_fact "a salmon swam"              "somon yüzdü"
bi_fact "a dog ran"                  "köpek koştu"
bi_fact "a horse ran"                "at koştu"
bi_fact "a wolf ran"                 "kurt koştu"
bi_fact "a deer ran"                 "geyik koştu"
bi_fact "a person walked"            "insan yürüdü"
bi_fact "a boy walked"               "oğlan yürüdü"
nap

log "=== animal sounds and daily verbs ==="
bi_fact "a dog barked"               "köpek havladı"
bi_fact "a cat meowed"               "kedi miyavladı"
bi_fact "a lion roared"              "aslan kükredi"
bi_fact "a bird sang"                "kuş öttü"
bi_fact "a duck quacked"             "ördek vakladı"
bi_fact "a bee buzzed"               "arı vızıldadı"
bi_fact "a snake hissed"             "yılan tısladı"
bi_fact "a person drank a water"     "insan suyu içti"
bi_fact "a cat drank a milk"         "kedi sütü içti"
bi_fact "a cook cooked a bread"      "aşçı ekmeği pişirdi"
bi_fact "a person slept"             "insan uyudu"
bi_fact "a dog jumped"               "köpek zıpladı"
bi_fact "a cat climbed a tree"       "kedi ağaca tırmandı"
bi_fact "a person carried a box"     "insan kutuyu taşıdı"
bi_fact "a person opened a door"     "insan kapıyı açtı"
bi_fact "a person closed a door"     "insan kapıyı kapattı"
nap

# --- Defeasible everyday denials (EN + TR) -----------------------------------
log "=== everyday defeasible denials ==="
bi_fact "a dog does not fly"         "köpek uçmaz"
bi_fact "a cat does not fly"         "kedi uçmaz"
bi_fact "a horse does not fly"       "at uçmaz"
bi_fact "a wolf does not fly"        "kurt uçmaz"
bi_fact "a bear does not fly"        "ayı uçmaz"
bi_fact "a lion does not fly"        "aslan uçmaz"
bi_fact "a mouse does not fly"       "fare uçmaz"
bi_fact "a fish does not fly"        "balık uçmaz"
bi_fact "a fish does not walk"       "balık yürümez"
bi_fact "a snake does not walk"      "yılan yürümez"
bi_fact "a whale does not walk"      "balina yürümez"
bi_fact "a cat does not bark"        "kedi havlamaz"
bi_fact "a mouse does not bark"      "fare havlamaz"
bi_fact "a dog does not meow"        "köpek miyavlamaz"
bi_fact "a bird does not bark"       "kuş havlamaz"
bi_fact "a house does not walk"      "ev yürümez"
nap

log "########## open-domain bilingual complete ##########"
