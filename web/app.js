import {avatarKey,beginPortraitFrame,clearPortraits,generatedAvatar,loadAppearance,portraitStats,tokenAvatarDetails,tokenPortrait} from './characters/appearance.js';
import {TransitionsPanel} from './scene/transitions-panel.js';
import {defaultTokenColor} from './scene/defaults.js';
import {elementPreviewTransforms,previewElement} from './scene/element-preview.js';
import {AreaEditor} from './map/area-editor.js';
import {CursorCoordinates} from './map/cursor-coordinates.js';
import {RenderDiagnostics} from './diagnostics/render-diagnostics.js';
import {NPCRecording} from './diagnostics/npc-recording.js';
import {VisionPredictor,headingDistance,polygonContains} from './vision/vision-prediction.js';
import {drawVisionCones,updateConeView} from './vision/vision-cones.js';
import {DEFAULT_VISION_VISUAL,EntityRevealFades} from './vision/vision-polish.js';
import {MAP_BACKGROUND,VisionControls,VisionMask,VisibleWalls,visionContains,updateVisionView,visionUIChanged,visionAreaUIChanged,visionInitiativeUIChanged} from './vision/vision.js';
import {spatialTargetStatus,drawSceneAreas,drawAreaShape,aimedArea,directionalArea,areaAimContour,AreaProjection,AreaBursts,areasAtPoint,areaInspectionLines,traceActionGuide,traceMovementGuide,actionDoorAt,drawActionDoors} from './actions/spatial-actions.js';
import {MapToolsRuntime,settingsOf,gridSpec,drawDimensionGuides,MIN_TOKEN_SIZE,MAX_TOKEN_SIZE} from './map/map-tools.js';
import {bindCampaignSnapshots} from './session/campaign-snapshot.js';
import {screenHistory} from './session/screen-history.js';
import {initCampaignLobby} from './session/player-auth.js';
import {closeMenu,coverEditor,uploadCover} from './session/lobby-ui.js';
import {journal,diag,commandMetadata,commandIntentMetadata,recordReceipt,gestureMetadata,failureMetadata,reconcileTransitions,diagnosticFetch} from './diagnostics/diagnostic-journal.js';
import {installPopupEscape,popupClose} from './ui/popup-close.js';
import {loadLayout,saveLayout,resetLayout,buildSheet,moveEntry,normalizeLayout,sheetStatGroup,resolveSheetTab,sheetEntryTab,removeSheetTab,sheetEntryVisible,revealSheetEntry} from './characters/character-sheet-layout.js';
import {groupSheetActionSources,knownActionFormula,shortActionFormula} from './actions/action-groups.js';
import {createInventoryCreator} from './inventory/inventory-creator.js';
import {renderReactionCard} from './actions/reaction-card.js';
import {installActionHint,setActionBlock} from './actions/action-hint.js';
import {actionFormulaPreviews,actionPreviewForSource,hasVariableRollMode,visibleActionPhases} from './actions/action-preview-index.js';
import {canPatchCharacterSnapshot} from './characters/character-live-update.js';
import {normalizeSheetSearch,searchCharacterSheet} from './characters/character-search.js';
import {currentStackAction,itemStacks} from './characters/item-stacks.js';
import {itemActionsForInventory,nestInventoryFields,itemResourceEntries,nonResourceInventoryFields} from './inventory/inventory-presentation.js';
import {SpatialIndex,ArtworkCache,LimitedMap,MetadataTouchTracker,artworkSpec,decodedSize,fitImageSize,fitPlansToBudget,resolveImageMemoryBudgetMiB,planLRUEviction} from './scene/rendering.js';
import {TokenEmotes,drawAnimatedReaction} from './tokens/token-emotes.js';
import {expireRemotePositions} from './tokens/motion-playback.js';
import {confirmedCombatPose,startConfirmedCombatMove,queueRemoteTokenPosition,drawHeadingWedge,drawTokens,shortCharacterID,showsTokenEffects,tokenEffectBadgeAt,turnArrowGeometry,TokenHeadingOverlay} from './tokens/token-renderer.js';
import {NPCPlayback} from './tokens/npc-playback.js';
import {NPCManagement,mergeNPCAdmin} from './map/npc-management.js';
import {preparationResourcePreview,waitingForCombatants,combatTokenError,effectiveCombatCost,rememberRealtimeMovementBlock,tokenMovementError,tokenStateRulesByStat,tokenStateMatches,tokenStateCondition} from './combat/combat-ui.js';
import {Outbox, Drafts, CacheWriteBudget,blockedMoveCorrection,sameValue} from './session/reliability.js';
import {ScenesRuntime,cameraCenter,cameraFromCenter,needsActiveTokenRequest} from './scene/scenes.js';
import {editableAsset,assetShortcut,updateAssetArea,finishAssetArea,groupBounds,transformGroup} from './scene/asset-selection.js';
import {assetLocked,RenderBoundaryFeather,FloorRenderBoundsPathCache,FloorRenderBoundsResourceCache,SceneRenderIndex,scenePrefetchRegion,scenePrefetchGuard,abortUnwantedImageLoads,clipFloorRenderBounds,drawPlayerWalkableOverlay,drawPlayerTransitionMarkers,drawSceneStack,drawTransitionOverlay,elementHandleAt,elementsAtPoint,compositeFloors,floorCameraBounds,inversePoint,orderedFloors,orderedLayers,pointInPlayableArea,pointInRenderBounds,renderBoundsAABB,transitionHit,transitionShape,transformTransitionEndpoint,transformedFromDrag} from './scene/scene-content.js';
import {SceneTreeRuntime} from './scene/scene-tree.js';
import {ObjectMasks,SceneObjectEditor,ObjectPresentation,isSceneObject} from './scene/scene-objects.js';
import {constrainTokenMovement,canMoveTokenSegment,straightTokenMovement,tokenPathHitsObstacle} from './map/movement-geometry.js';
import {ObstacleEditor} from './map/obstacle-editor.js';
import {tagIcon} from './rules/tag-icons.js';
import {guideModel,SpatialGuide} from './combat/movement-guide.js';
import {movementLimited,paidTurn,formatMovement,movementContext,movementContextValid,movementStatus,movementPreviewKey,acceptMovementCrossingPreview,hasMovementPassage} from './combat/combat-movement.js';
import {motionInput,rememberTurn,resumeMotionSequence,normalizeHeading,headingStep,cursorHeading,rpgHeading,followRpgCamera,movementHeading,steeringState,smoothHeading,confirmedLookHeading,commitAimHeading,keyboardDirection,combatWheelHeading,controlHints,currentTokenPosition,transitionView} from './tokens/token-controls.js';
import {CharacterCatalog,CharacterWatch,statInputValue,statValueFromInput,actionDependencies} from './characters/characters.js';
import {DefinitionsEditor} from './rules/definitions.js';
import {ActionTargetPicker,displayRulesetValue,actionFeedback,actionStartBlocked,modeStartReason,preparationBlock,fixedPriceReason,localActionBudgetError,localActionTargeting,preparationRadius,preparationQuoteForRadius,selectedPreparationRadius,activeActionCostOptions,selectableActionModes,preparationModesFor,actionCostPresentation,previewActionAllowed} from './rules/ruleset-sheet.js';
import {ActionProgressPanel,phaseFormula,formatRuleDistances,actionTargetProgressChanged} from './actions/action-progress.js';
import {RollHUD} from './actions/roll-hud.js';
import {CharacterTracePanel} from './characters/character-trace.js';
import {collectStatDependencies,catalogDefinitionFields,catalogDerivedFields,catalogActionEntries,catalogFullPath,catalogParentPath} from './rules/stat-catalog.js';
import {ManeuverSight} from './vision/maneuver-sight.js';
import {FogOfWar} from './vision/fog.js';
import {VisionMemory,memoryProgress} from './vision/vision-memory.js';
import {ActionVisualGate,ObjectReactionGate,ActionPresentationReady,receiveCharacterDisplay,receiveCombatHud,movementDisplay} from './actions/action-visual-gate.js';
import {movementImpactTime,ActionImpacts} from './actions/action-impacts.js';
import {derivedDisplayName,humanTargetName} from './rules/ruleset-presentation.js';
import {ActionTraceJournal} from './actions/action-trace-journal.js';
import {itemActionPresentation,ActionReferencePanel,renderActionReference} from './actions/action-reference.js';
import {EffectReferencePanel,characterEffectsFromSnapshot,effectCounts,effectDefinitionId,effectKey,effectMatches,renderEffectCard,renderEffectRow} from './characters/character-effects.js';
import {ResourceOverlayEditor} from './characters/resource-overlay-editor.js';
import {presetDraft,presetDraftChanged,presetSavePayload} from './rules/preset-sheet.js';
import {MechanicEditor} from './rules/mechanic-editor.js';
import {createDicePanel,DiceAnimator,DiceRuntime,MAX_PENDING_ANIMATIONS} from './dice/dice.js';
import {DiceRendererAdapter,ROLL_ANIMATION_TIMEOUT_MS} from './dice/dice-renderer.js';
import {CampaignMediaLibrary} from './library/media-library.js';
import {ViewportPreviews,libraryFilesZip} from './library/library-explorer.js';
import {icon as bestiaryIcon} from './library/bestiary-layout.js';
import {Bestiary} from './library/bestiary.js';
import {ObjectPresetCatalog,OBJECT_PRESET_DRAG,objectActionChoices,objectPlacementLayer,objectAssignmentTarget} from './library/object-presets.js';
import {installAppearance} from './themes/settings.js';
import {paint} from './themes/theme.js';
import {ArtworkImage,CharacterArtwork} from './characters/character-artwork.js';
import {GeometryFloorGrid, SceneWorkspace, sheetAvailable, combatFocusTarget, installWorkspaceMenus} from './ui/workspace.js';
const $ = id => document.getElementById(id);
import {SettingsCenter} from './ui/settings.js';
import {campaignExplorer} from './library/campaign-explorer.js';
let sceneUI,workspaceMenus,settingsCenter;
const isGM=member=>!!member&&!member.revoked&&(member.gm||member.role==='gm');
const isEditorView=()=>!!state&&isGM(state.you)&&!state.playerPreview&&!previewSwitchPending;
const usesPlayerInteraction=()=>!!state&&!isEditorView();
let playerDetails=false;
const detailedRules=()=>isEditorView()||!!state&&!isGM(state.you)&&playerDetails;
const canReadStatTrace=snapshot=>detailedRules()&&!!(snapshot?.traceAvailable||snapshot?.statTraces);
const characterPanel=document.createElement('section');
characterPanel.id='characterPanel';
characterPanel.hidden=true;
characterPanel.innerHTML=`
  <div class="character-topbar">
    <button id="characterMechanicsToggle" type="button" class="subtle character-tool" title="Настроить персонажа" aria-label="Настроить персонажа" aria-expanded="false">Настроить</button>
    <button id="characterPersistentToggle" type="button" hidden>${bestiaryIcon('person')}</button>
    <button id="characterCenter" type="button" hidden title="К персонажу на карте" aria-label="К персонажу на карте">${bestiaryIcon('search')}</button>
    <button id="characterFloatToggle" type="button" hidden title="Открыть в отдельном окне" aria-label="Открыть в отдельном окне">${bestiaryIcon('float')}</button>
    <button id="characterClose" type="button" class="subtle" title="Закрыть чарлист" aria-label="Закрыть чарлист">${bestiaryIcon('close')}</button>
  </div>
  <div id="characterPending" class="muted" hidden>Загрузка персонажа…</div>
  <div id="characterUnavailable" class="muted" hidden>Персонаж недоступен.</div>
  <div id="characterSummary" hidden>
    <div class="character-head">
      <button type="button" class="character-avatar" disabled><img id="characterAvatar" alt="" hidden><span id="characterAvatarEmpty">◇</span></button>
      <div class="character-head-text"><h2 id="characterName"></h2><p id="characterSubtitle" class="muted"></p><label id="characterDescriptionRow" hidden>Описание персонажа<textarea id="characterDescription" maxlength="2000" rows="2" placeholder="Описание персонажа" aria-label="Описание персонажа"></textarea></label>
        <small id="characterLocation" class="muted" hidden></small>
      </div>
      <button id="characterLayoutToggle" type="button" class="subtle character-tool" hidden aria-hidden="true" tabindex="-1">☷</button>

    </div>
    <p id="characterCombatNotice" class="character-combat-notice" role="status" hidden></p>
    <p id="characterLayoutHint" class="character-layout-hint" hidden></p>
    <div id="characterEditHeader" class="character-edit-header" hidden>
      <div id="characterEditIdentity" class="character-edit-identity"></div>
      <div class="character-edit-footer"><span id="characterEditFeedback" role="status" class="muted"></span></div>
    </div>
    <div id="characterAddToolbar" class="character-add-toolbar" hidden><button id="characterAddToggle" type="button" class="subtle">＋ Добавить</button><span class="muted">Статы и действия</span></div>
    <section id="characterAddPopover" class="character-add-popover" hidden><div id="characterAddActionRow"></div></section>
    <div id="characterSearchBar" class="character-global-search">
      <svg viewBox="0 0 24 24" width="17" height="17" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true"><circle cx="10.5" cy="10.5" r="6.5"/><path d="m16 16 4 4"/></svg>
      <input id="characterGlobalSearch" type="search" placeholder="Поиск по персонажу…" aria-label="Поиск по действиям, статам, предметам и эффектам" autocomplete="off" />
      <button id="characterSearchClear" type="button" class="subtle" aria-label="Очистить поиск" title="Очистить поиск" hidden>×</button>
    </div>
    <div class="character-tabs-strip">
      <button id="characterTabsPrev" type="button" class="subtle character-tabs-arrow" aria-controls="characterLayoutTabs" aria-label="Прокрутить вкладки влево" title="Предыдущие вкладки" disabled>‹</button>
      <div id="characterLayoutTabs" class="character-tabs character-layout-tabs" role="tablist" aria-label="Вкладки персонажа"></div>
      <button id="characterTabsNext" type="button" class="subtle character-tabs-arrow" aria-controls="characterLayoutTabs" aria-label="Прокрутить вкладки вправо" title="Следующие вкладки" disabled>›</button>
    </div>
    <div id="characterLayoutContent"></div>
    <div class="character-tabs" id="characterLegacyTabs" hidden role="tablist" aria-label="Разделы персонажа">
      <button id="characterTabStats" type="button" role="tab" aria-controls="characterStatsTab">Статы</button>
      <button id="characterTabActions" type="button" role="tab" aria-controls="characterActionsTab">Действия</button>
    </div>
    <div id="characterStatsTab" role="tabpanel" aria-labelledby="characterTabStats">
      <section class="character-section"><h3>Характеристики</h3><div id="characterStats" class="character-stat-grid"></div></section>
      <section class="character-section"><h3>Характеристики с текущим значением</h3><div id="characterResources" class="character-resource-list"></div></section>
    </div>
    <div id="characterActionsTab" role="tabpanel" aria-labelledby="characterTabActions" hidden>
      <div id="characterActions" class="character-action-grid"></div>
    </div>
    <details id="characterSettingsPanel" class="character-settings" hidden>
      <summary>Свойства персонажа</summary>
      <details id="characterIdentitySection" class="character-settings-section"><summary>Персонаж</summary>
        <label id="characterRenameRow">Имя персонажа<input id="characterRename" maxlength="200"></label>

      </details>
      <details id="characterMechanicsSection" class="character-settings-section" hidden><summary>Редактирование механики</summary>
        <h4>Параметры персонажа</h4>
        <div class="character-parameter-current"><strong>Характеристики</strong><div id="characterStatEditor"></div><strong>Отслеживаемые характеристики · исходные значения</strong><div id="characterResourceInitialEditor"></div></div>
        <form id="characterParameterAdd" class="character-resource-add character-parameter-add">
          <strong>Добавить характеристику или действие</strong>
          <div class="character-add-stat"><select id="characterParameterKind"><option value="all">Все</option><option value="stat">Характеристики</option><option value="resource">Ресурсы</option></select><input id="characterParameterSearch" placeholder="Поиск параметра…" aria-label="Поиск параметра"></div>
          <label>Из существующих<select id="characterParameterSelect" required></select></label>
          <label id="characterParameterValueLabel">Значение<input id="characterParameterValue" type="number" step="1" value="0"></label>
          <label id="characterParameterBooleanRow" class="check" hidden><input id="characterParameterBoolean" type="checkbox"> Включено</label>
          <button type="submit" class="primary wide">Добавить персонажу</button>
          <details id="characterParameterNew" class="character-parameter-new"><summary>Создать новое… (GM)</summary>
            <p class="muted">Новое определение будет доступно в кампании, но назначится только этому персонажу.</p>
            <label>Название<input id="characterParameterName" maxlength="200" placeholder="Например, Удача"></label>
            <label>Вид<select id="characterParameterNewKind"><option value="stat">Характеристика</option><option value="resource">Ресурс</option></select></label>
            <label>Тип<select id="characterParameterNewType"><option value="integer">Число</option><option value="boolean">Да / нет</option><option value="string">Строка</option></select></label>
            <label>Технический ID (можно изменить)<input id="characterParameterNewID" maxlength="128" placeholder="Создаётся автоматически"></label>
            <label id="characterParameterNewValueLabel">Значение<input id="characterParameterNewValue" type="number" step="1" value="0"></label>
            <label id="characterParameterNewBooleanRow" class="check" hidden><input id="characterParameterNewBoolean" type="checkbox"> Включено</label>
            <button id="characterParameterCreate" type="button" class="subtle wide">Создать и добавить</button>
          </details>
        </form>
        <h4>Действия</h4><div id="characterActionRemoveList"></div>
        <div id="characterActionManage" hidden><select id="characterActionAdd"></select><button id="characterActionAddButton" class="subtle wide" type="button">Добавить действие</button><button id="characterActionMore" class="subtle wide" type="button" hidden>Ещё действия</button></div>
        <button id="editCharacterPreset" class="subtle wide" type="button" hidden>Редактировать шаблон</button>
      </details>
      <details id="characterLinkSection" class="character-settings-section gm" hidden><summary>Связь токена с персонажем</summary>
        <div id="characterGM" class="character-gm"><label>Создать из пресета<select id="characterPreset"></select></label><button id="characterCreatePreset" class="primary wide" type="button">Сменить персонажа: новый из шаблона</button><button id="characterPresetMore" class="subtle wide" type="button" hidden>Ещё пресеты</button><div class="divider"></div><label>Сохранённый персонаж<select id="characterRoster"></select></label><button id="characterLink" class="subtle wide" type="button">Сменить на существующего персонажа</button><button id="characterRosterMore" class="subtle wide" type="button" hidden>Показать ещё</button></div>
      </details>
      <details id="characterTechnicalSection" class="character-settings-section gm" hidden><summary>Техническая информация</summary><dl class="character-technical"><dt>Character ID</dt><dd id="characterTechnicalID"></dd><dt>Пресет</dt><dd id="characterTechnicalPreset"></dd><dt>Механика</dt><dd id="characterTechnicalMechanics"></dd><dt>Artwork</dt><dd id="characterTechnicalArtwork"></dd></dl></details>
    </details>
  </div>`;
document.querySelector('.inspector .panel-heading').after(characterPanel);
const characterTopbar=characterPanel.querySelector('.character-topbar');
const dockNavigation=$('dockNavigation');
dockNavigation.append(characterTopbar);
const collectionFooter=document.createElement('div');
collectionFooter.className='collection-footer';collectionFooter.hidden=true;
collectionFooter.innerHTML='<small class="muted"></small><button type="button" class="primary">Сохранить</button>';
collectionFooter.querySelector('button').onclick=()=>saveCharacterEdit();
characterPanel.append(collectionFooter);
// Settings remain reachable if a linked character becomes unavailable.
$('characterSummary').after($('characterSettingsPanel'));
$('characterSettingsPanel').querySelector('summary').after($('properties'));
// Identity editing belongs to the header itself.
$('characterHeadNameSlot')?.remove();
const characterNameRow=$('characterRenameRow');
$('characterName').after(characterNameRow);
const sheetHint=$('characterLayoutHint');
const sheetHintPanel=document.createElement('aside');sheetHintPanel.className='character-sheet-hint-panel';sheetHintPanel.hidden=true;
const sheetHintHead=document.createElement('div');sheetHintHead.className='character-sheet-hint-head';
const sheetHintTitle=document.createElement('strong');sheetHintTitle.textContent='Настройка чарлиста';
const sheetHintClose=document.createElement('button');sheetHintClose.type='button';sheetHintClose.className='character-sheet-hint-close';sheetHintClose.textContent='×';sheetHintClose.title='Закрыть подсказку';sheetHintClose.setAttribute('aria-label','Закрыть подсказку');
sheetHintHead.append(sheetHintTitle,sheetHintClose);
const sheetHintDismiss=document.createElement('button');sheetHintDismiss.type='button';sheetHintDismiss.className='character-sheet-hint-dismiss';sheetHintDismiss.textContent='Больше не показывать';
sheetHintPanel.append(sheetHintHead,sheetHint,sheetHintDismiss);$('stage').append(sheetHintPanel);
const SHEET_HINT_KEY='atlas-character-edit-hint-hidden:v1';
let sheetHintDismissed=false;
try{sheetHintDismissed=localStorage.getItem(SHEET_HINT_KEY)==='1';}catch{}
let sheetHintClosed=false;
sheetHintClose.onclick=()=>{sheetHintClosed=true;sheetHintPanel.hidden=true;};
sheetHintDismiss.onclick=()=>{sheetHintDismissed=true;sheetHintPanel.hidden=true;try{localStorage.setItem(SHEET_HINT_KEY,'1');}catch{}};
const characterAvatarFrame=$('characterAvatar').closest('.character-avatar');
const characterAvatarWrap=document.createElement('div');characterAvatarWrap.className='character-avatar-wrap';
characterAvatarFrame.before(characterAvatarWrap);characterAvatarWrap.append(characterAvatarFrame);
$('characterEditIdentity').hidden=true;
$('characterAddPopover').append($('characterParameterAdd'));
$('characterAddActionRow').append($('characterActionManage'));
$('characterParameterKind').innerHTML='<option value="all">Все</option><option value="stat">Характеристики</option><option value="action">Действия</option>';
const actionSelectLabel=document.createElement('label');actionSelectLabel.id='characterExistingActionLabel';actionSelectLabel.hidden=true;actionSelectLabel.innerHTML='Действие<select id="characterExistingAction"></select>';
$('characterParameterSelect').closest('label').after(actionSelectLabel);

const characterRecoveryToggle=document.createElement('button');characterRecoveryToggle.id='characterRecoveryToggle';characterRecoveryToggle.type='button';characterRecoveryToggle.className='subtle wide';characterRecoveryToggle.textContent='Сменить персонажа';characterRecoveryToggle.hidden=true;$('characterUnavailable').after(characterRecoveryToggle);characterRecoveryToggle.onclick=()=>{characterSettingsOpen=!characterSettingsOpen;$('characterSettingsPanel').hidden=!characterSettingsOpen;$('characterSettingsPanel').open=characterSettingsOpen;};
const tokenCreateControls=document.createElement('div');
tokenCreateControls.id='tokenCreateControls';tokenCreateControls.className='token-create-panel';tokenCreateControls.hidden=true;
tokenCreateControls.innerHTML=`
  <div class="token-create-title">Добавить на сцену</div>
  <button id="addTokenGroup" type="button" class="token-create-choice"><span class="token-create-choice-icon" aria-hidden="true">▦</span><span><strong>Группа пустых токенов</strong><small>Указать количество и выделить область</small></span></button>
  <button id="addEmptyToken" type="button" class="token-create-choice"><span class="token-create-choice-icon" aria-hidden="true">◇</span><span><strong>Пустой токен</strong><small>Без изображения и шаблона</small></span></button>
  <button type="button" class="token-create-choice" data-token-catalog="presets"><span class="token-create-choice-icon" aria-hidden="true">▦</span><span><strong>Из шаблона</strong><small>Создать нового персонажа из ruleset</small></span></button>
  <button type="button" class="token-create-choice" data-token-catalog="roster"><span class="token-create-choice-icon" aria-hidden="true">♙</span><span><strong>Существующий персонаж</strong><small>Разместить сохранённого в кампании</small></span></button>
  <button id="addImageToken" type="button" class="token-create-choice"><span class="token-create-choice-icon" aria-hidden="true">▧</span><span><strong>Загрузить изображение</strong><small>Создать персонажа с аватаром</small></span></button>
  <section id="tokenCatalogPicker" class="token-catalog-picker" hidden aria-label="Выбор персонажа или шаблона">
    <div class="token-catalog-tabs" role="tablist"><button id="tokenCatalogRosterTab" type="button" role="tab">♟ Персонажи</button><button id="tokenCatalogPresetsTab" type="button" role="tab">▦ Каталог</button></div>
    <label class="token-catalog-search"><span aria-hidden="true">⌕</span><input id="tokenCatalogSearch" type="search" placeholder="Поиск…" autocomplete="off" aria-label="Поиск в каталоге"></label>
    <div id="tokenCatalogList" class="token-catalog-list" role="listbox"></div>
    <p id="tokenCatalogEmpty" class="muted" hidden>Ничего не найдено</p>
    <div class="token-catalog-actions"><button id="tokenCatalogMore" type="button" class="subtle">Показать ещё</button><button id="tokenCatalogCancel" type="button" class="subtle">Отмена</button><button id="tokenCatalogEditPreset" type="button" class="subtle" hidden>Редактировать шаблон</button><button id="tokenCatalogPlace" type="button" class="primary">Разместить</button></div>
  </section>`;
$('tokens').before(tokenCreateControls);
const characterIDToggle=document.createElement('button');characterIDToggle.id='characterIDToggle';characterIDToggle.className='subtle gm';characterIDToggle.type='button';characterIDToggle.title='Показывать короткие Character ID';characterIDToggle.textContent='Показывать ID персонажей';$('interfaceAccentToggle').before(characterIDToggle);
let obstacleProjectionSocket;
let visionControls,visionHoverID='',visionProbe=null;
// The RPG view outlives individual WASD gestures, including a portal crossing.
// No command or geometry history is accumulated by the controls.
let followLook=true,followCamera=false,transitionFollow=null,rpgContext='',controlCursor=null,aimSession=null,planPan=null,controlFrame=0;
let rpgView=null;
const rpgOptions=[
 {key:'lead',label:'Упреждение камеры',unit:'%',initial:90,max:100},
 {key:'halfLife',label:'Плавность камеры',unit:' мс',initial:80,max:200,step:10},
 {key:'lookRadius',label:'Мёртвая зона взгляда',unit:' пикс.',initial:24,max:96}
];
const rpgSettings={};
const moveKeys=new Set(),movementKeys=new Set(['KeyW','KeyA','KeyS','KeyD']);
const visibleWalls=new VisibleWalls(),tokenHeadingOverlay=new TokenHeadingOverlay(),visionMask=new VisionMask($('stage')),visionPredictor=new VisionPredictor(),areaProjection=new AreaProjection(),entityReveals=new EntityRevealFades();
let visionVisual=DEFAULT_VISION_VISUAL,visionVisualRevision=-1;
let visionFollow=null;
import {installEditorHistory,sendEdit,maxGestureBytes} from './map/editor-history.js';
import {installCombatHistory} from './map/combat-history.js';
let refreshEditorHistory=()=>{},refreshCombatHistory=()=>{};
const CONTENT_COMMANDS=new Set(['editorElements','move','final','combatMove','visionDirection','visionDirectionFinal','visionDirectionPreview','properties','create','delete','floorCreate','floorUpdate','floorDelete','layerCreate','layerUpdate','layerDelete','elementCreate','elementUpdate','elementDelete','elementPreview','elementTransform','transitionCreate','transitionUpdate','transitionDelete','transitionVisibility','assetRetention','addWalkableRect','subtractWalkableRect','moveWalkableComponent','deleteWalkableComponent','setWalkableMode','setRenderBounds','clearRenderBounds','editAreaGeometry','saveAreaDraft','saveObstacleDraft','patchObstacles','setObstacleSettings','resetFog','mapToolsSet','initiativeUpdate','areaCreate','areaDelete','areaGeometrySet']);
const UPLOAD_LIMIT_BYTES=256*1024*1024;
// Mutable only so the isolated profiler can compare Canvas lifecycles. Normal
// application code never replaces the surface in this iteration.
let canvas = $('board'), ctx = canvas.getContext('2d');
const coordinateToggle=document.createElement('button'),coordinateLabel=document.createElement('div');
coordinateToggle.type='button';coordinateToggle.className='gm coordinate-toggle';coordinateToggle.hidden=true;
coordinateToggle.textContent='XY';coordinateToggle.title='Координаты сцены под курсором';
coordinateToggle.setAttribute('aria-label',coordinateToggle.title);coordinateToggle.setAttribute('aria-pressed','false');
coordinateLabel.className='cursor-coordinates';coordinateLabel.hidden=true;
$('grid').after(coordinateToggle);$('stage').append(coordinateLabel);
const cursorCoordinates=new CursorCoordinates(canvas,coordinateToggle,coordinateLabel,isEditorView);
function setConnectionStatus(message,connected){
 const button=$('connection');
 button.textContent=message;
 if(connected!==undefined)button.classList.toggle('connected',connected);
 settingsCenter?.recorder?.updateIndicator();
}
const saveStatus=document.createElement('span');saveStatus.id='saveStatus';saveStatus.className='status';saveStatus.hidden=true;$('connection').after(saveStatus);
const elementOffscreenNote=document.createElement('p');elementOffscreenNote.id='elementOffscreenNote';elementOffscreenNote.className='muted';elementOffscreenNote.textContent='Элемент вне загруженной области. Центрируйте его, чтобы менять положение, размер и поворот.';$('elementProperties').prepend(elementOffscreenNote);
let storageDegraded='';
function commitStatus(message){saveStatus.textContent=message;saveStatus.classList.toggle('danger',!!storageDegraded);saveStatus.hidden=!storageDegraded;}
function fatal(message,event='client.fatal',error){diag('error',event,{error_type:error?.name});clearTimeout(campaignSnapshotTimer);stopped=true;clearTimeout(reconnectTimer);clearTimeout(commandTimer);clearTimeout(positionCommandTimer);clearTimeout(saveRetry);clearTimeout(positionSaveRetry);socket?.close();setConnectionStatus(message,false);commitStatus('Восстановление остановлено');toast(message);}
function updateCommandStatus(){let pendingScenes=0;for(const cmd of outbox?.data.queue||[])if(cmd.type==='sceneCreate')pendingScenes++;scenes.setPending(pendingScenes);if(storageDegraded){commitStatus(storageDegraded);return;}const count=(outbox?.data.queue.length||0)+(positionOutbox?.data.queue.length||0);commitStatus(count?`Ожидают подтверждения: ${count}`:'Изменения приняты');}
const deferredCommands=new WeakMap();
const timedOutCommands=new WeakMap();
function deferNPCCommand(msg,connection){
 const position=msg.client===positionOutbox?.data.client,target=position?positionOutbox:outbox;
 const cmd=target?.data.queue[0];
 if(!target?.inflight||!cmd||msg.client!==cmd.client||msg.seq!==cmd.seq||msg.errorCode!=='npcBacklog')return;
 // Reuse the ACK timer. ACK, disconnect and shutdown cancel the retry too.
 const delay=Math.min(1600,(deferredCommands.get(cmd)||100)*2);
 deferredCommands.set(cmd,delay);
 clearTimeout(position?positionCommandTimer:commandTimer);
 const timer=setTimeout(()=>{
  if(!stopped&&socket===connection&&connection.readyState===WebSocket.OPEN&&target.inflight&&target.data.queue[0]===cmd)target.retry();
 },delay);
 if(position)positionCommandTimer=timer;else commandTimer=timer;
 if(npcManager.report.active)npcManager.report.event('Сервер обрабатывает движение NPC · повтор команды через '+delay+' мс');
}
function awaitCommandAck(cmd,position,connection){
 const target=position?positionOutbox:outbox;
 if(stopped||socket!==connection||connection.readyState!==WebSocket.OPEN||!target?.inflight||target.data.queue[0]!==cmd)return;
 diag('warn','command.ack_timeout',commandMetadata(cmd));
 if(timedOutCommands.get(cmd)!==connection){
  timedOutCommands.set(cmd,connection);
  if(npcManager.report.active)npcManager.report.event('Таймаут подтверждения команды '+cmd.type+' · повтор по открытому соединению');
  target.retry();
  return;
 }
 if(npcManager.report.active)npcManager.report.event('Повторный таймаут подтверждения команды '+cmd.type+' · переподключение');
 connection.close();
}
function initOutbox(){
  try {
    const make=(key,position)=>new Outbox(sessionStorage,key,cmd=>{
      if(!sendEdit(cmd,send))return false;
      if(journal.enabled('debug'))diag('debug','command.sent',commandMetadata(cmd));
      const connection=socket,onTimeout=()=>awaitCommandAck(cmd,position,connection);
      if(position){clearTimeout(positionCommandTimer);positionCommandTimer=setTimeout(onTimeout,8000);}
      else{clearTimeout(commandTimer);commandTimer=setTimeout(onTimeout,8000);}
      return true;
    },updateCommandStatus,(cmd,error,errorCode,receipt)=>{
      recordReceipt(cmd,error,errorCode,receipt);
      if(cmd.generation||cmd.npcSpawn?.previewId)bestiary.api.receipt(cmd,error,receipt);
      if(error?.startsWith('Граница истории боя изменится.')&&isEditorView()&&state.combatHistory){
       const {epoch,version}=state.combatHistory;
       if(confirm(error)){
        const {type,client,seq,...data}=cmd;
        queueMicrotask(()=>queueCommand(type,{...data,combatBoundary:{epoch,version}}));
        return;
       }
      }
      if(cmd.type==='actionExecute'&&npcManager.report.active)npcManager.report.event(error?'Действие отклонено':'Действие подтверждено');
      if(cmd.type==='npcSpawn')npcManager.spawnReceipt(cmd,error);
      areaEditor.receipt(cmd,error);
      if(error&&cmd.type==='floorUpdate'&&cmd.floorProperties?.renderFeather!=null&&sceneTree.section==='boundaries')sceneTree.rebuild();
      dirty=true;
      dice.handleReceipt(cmd,receipt);
      if(cmd.actionStep||cmd.action)actionProgressPanel.receipt(cmd,receipt);
      if(cmd.maneuverAnswer||cmd.preparation)actionProgressPanel.render();
      if(receipt.objectReaction){const reaction=receipt.objectReaction;objectReactionGate.defer(reaction.executionId,()=>{if(reaction.sceneId!==objectContext())return;dice.showObjectReaction(reaction);if(reaction.media)objectPresentation.handle({...reaction,type:'objectImage'});});}
      if(Number.isSafeInteger(receipt.actionGeneration))actionGeneration=receipt.actionGeneration;
      if(cmd.type==='actionExecute'&&!error){const result=receipt.action;if(result&&!result.workflowId&&!result.roll&&!result.messages?.length&&!receipt.details?.changes?.length&&!receipt.objectReaction)toast('Действие выполнено');}
      if(cmd.type==='characterItemEquip')renderCharacterPanel();
      if(cmd.type==='characterItemMove'&&!error){
       const message={give:'Предмет передан. Получатель может его надеть.',drop:'Предмет на земле у токена.',take:'Предмет в инвентаре. Наденьте его для использования.'}[cmd.itemMove];
       // A receipt can arrive between invalidation and replacement of the
       // watched sheet. Keep the notice with the inventory that initiated it.
       inventoryMoveNotice={characterId:cmd.characterId,message,until:Date.now()+5000};
       if(characterBrowseID===cmd.characterId&&characterActiveTab==='inventory'&&!characterSearching()){
        if(cmd.itemMove==='take')characterInventoryFilter='all';
        closeInventoryDrawer();
        renderCharacterPanel();
       }else toast(message);
      }
      if(!position)inventoryCreator.handleCompleted(cmd,error);
      definitionsEditor.handleCompleted(cmd,error);
 settingsCenter?.receipt(cmd,error);
      if(cmd.type==='characterTraceEdit'&&characterTracePanel.complete(cmd,error)){
        if(!error&&characterTracePanel.openId)openCharacterTrace(characterWatch.snapshot,characterTracePanel.openId,true);
        updateEditButtons();
      }
      if(error){
        if(position&&cmd.type==='visionDirectionFinal'&&aimSession?.id===cmd.token?.id&&cmd.sceneId===state?.scene?.id&&(cmd.previewRevision||0)===(state.previewRevision||0)){aimSession=null;controlCursor=null;visionFollow=null;}
        if(['final','combatMove'].includes(cmd.type)&&cmd.sceneId===state?.scene?.id){
          const token=state.tokens?.[cmd.token?.id];
          if(receipt.stateBlocked){rememberRealtimeMovementBlock(state,token);cancelStaleMovement();}
          showMovementNotice(token,error,cmd.token);
        }
        else if(errorCode!=='movementBlocked'){toast(error,true,cmd.action?.target?cmd.action.actionId:'');commitStatus(actionFeedback(error));}
        if(cmd.type==='actionExecute'&&cmd.action?.modeId)refreshActionModeProjection(cmd.action.characterId);
        if(cmd.type==='characterEdit'&&characterEditSession?.characterId===cmd.characterId){characterEditSession.saving=false;characterEditSession.conflict=/changed|revision|conflict/i.test(String(error));characterEditSession.saveError=error;updateEditButtons();}if(cmd.type.startsWith('character')){if(cmd.statId&&sameValue(characterDrafts.get(cmd.characterId)[cmd.statId],cmd.statValue))pendingNewStats.delete(`${cmd.characterId}/${cmd.statId}`);renderCharacterPanel();}
        if(cmd.type==='transitionCreate'&&transitionDraft?.phase==='awaitingCreate'){transitionDraft={...transitionDraft,phase:'placingB',endpointB:null};delete transitionDraft.priorIds;fillTransitionProperties();}
        if(cmd.type==='elementTransform'&&cmd.sceneId===state?.scene?.id){send({type:'sync'});fillElementProperties();}
         if(cmd.type==='transitionVisibility')send({type:'sync'});
         if(cmd.type==='transitionUpdate'){transitionPropertyDrafts.delete(cmd.transition.id);send({type:'sync'});}
      }else if(cmd.type==='properties'){drafts.confirm(cmd.token.id,cmd.properties);if(cmd.sceneId===state?.scene?.id)fillProperties();}
      else if(cmd.type==='elementUpdate'){elementDrafts.confirm(cmd.element.id,cmd.elementProperties||{});if(cmd.sceneId===state?.scene?.id)fillElementProperties();}
      else if(cmd.type==='elementTransform'){elementDrafts.confirm(cmd.element.id,cmd.element.transform);if(cmd.sceneId===state?.scene?.id)fillElementProperties();}
      else if(cmd.type==='transitionUpdate'){transitionPropertyDrafts.confirm(cmd.transition.id,{name:cmd.transition.name});if(cmd.sceneId===state?.scene?.id)fillTransitionProperties();}
      else if(cmd.type==='characterEdit'){const d=characterEditSession;if(d?.characterId===cmd.characterId){const snapshot=characterWatch.snapshot;releaseEditSession();sheetEdit=!d.leaveAfterSave&&snapshot?.characterId===d.characterId;if(sheetEdit)characterEditSession=makeCharacterEdit(snapshot);else characterSettingsOpen=false;applyEditPlacements(d);renderCharacterPanel();d.afterSave?.();}}
      else if(cmd.type==='characterStatSet'){
        characterDrafts.confirm(cmd.characterId,{[cmd.statId]:cmd.statValue});
        const key=`${cmd.characterId}/${cmd.statId}`;if(pendingNewStats.delete(key))toast(`Создана характеристика ${cmd.statId} в кампании`);
        renderCharacterPanel();
      }
      else if(cmd.type==='characterStatReset'){characterDrafts.confirm(cmd.characterId,{[cmd.statId]:undefined});renderCharacterPanel();}
      else if(cmd.type==='characterParameterAdd')clearCharacterParameterDraft(!!cmd.statDefinition);
      else if(cmd.type==='characterSetPersistent'||cmd.type==='characterCreateSaved'){refreshCharacterCatalog();bestiary.changed();
       if(!error&&cmd.type==='characterSetPersistent'&&cmd.presetId&&presetSheetState?.id===cmd.presetId){
        if(!cmd.persistent)openBestiary();
        else if(receipt.characterId)bestiary.openSheet({id:receipt.characterId,persistent:true,folder:bestiary.sheetContext?.folder},floatingSheet);
       }
       if(!error&&cmd.type==='characterCreateSaved'&&cmd.collection&&!cmd.collection.source&&!cmd.presetId&&receipt.characterId&&bestiary.opened)bestiary.openSheet({id:receipt.characterId,persistent:true},false);
      }
      if(cmd.type==='resourceOverlayConfigSet')resourceOverlayEditor.onSaved(error,resourceOverlayState().resourceOverlays);
      if(cmd.type==='initiativeUpdate'&&cmd.sceneId===state?.scene?.id){mapTools.initiativeReceipt(cmd.initiativeCommand||{},error);mapTools.refreshUI();}
      else if(cmd.sceneId===state?.scene?.id){
        if(cmd.type==='setObstacleSettings')obstacleEditor.updateSceneVisibility();
        if(cmd.type==='mapToolsSet'||cmd.type==='setObstacleSettings'||cmd.type==='resetFog')mapTools.refreshUI();
      }
      if(position)attemptPreviewSwitch();
    },(event,cmd)=>{const level=event==='enqueued'?'info':'debug';if(journal.enabled(level))diag(level,`command.${event}`,event==='enqueued'?commandIntentMetadata(cmd):commandMetadata(cmd));});
    outbox=make(`atlas-outbox/${credentials.session}/${campaignStorageID()}`,false);
    positionOutbox=make(`atlas-position-outbox/${credentials.session}/${campaignStorageID()}`,true);
    resumeMotionSequence(positionOutbox.data.queue);
    // Manual poses belong to the previous input session. Keep other durable transforms.
    positionOutbox.cancelPositions(()=>true);
    updateCommandStatus();
  }catch(e){fatal('Не удалось прочитать очередь команд браузера','outbox.read_failed',e);}
}
// A confirmed edit must obtain its receipt only after the user accepts.
function queueConfigured(type,payload,mask){
 const id=payload.characterId,context=bestiary.sheetContext;
 if(!bestiary.actions.inCollection(id))return queueCommand(type,payload);
 return bestiary.actions.confirmChanges(id,mask).then(ok=>{
  if(!ok||context!==bestiary.sheetContext||!bestiary.actions.inCollection(id)||sheetSnapshot()?.characterId!==id)return false;
  return queueCommand(type,{...payload,collection:{propagate:true}});
 });
}
function queueCommand(type,payload,sceneID=state?.scene?.id){
 if(campaign?.simulation?.paused&&!isGM(campaign.you)&&type!=='characterHotkeySet'&&type!=='characterReactionSet'){
  toast('Игра приостановлена до возвращения ведущего');return false;
 }
 if(state?.battleContext&&(type.startsWith('character')||['combatMove','maneuverAnswer','actionExecute','prepareReaction','cancelReaction','initiativeUpdate','areaCreate','areaDelete','areaGeometrySet','visionDirection'].includes(type)))payload={...payload,battleContext:state.battleContext};
 if((type==='patchObstacles'||type==='editorElements')&&new TextEncoder().encode(JSON.stringify(payload)).length>maxGestureBytes-1024){toast('Группа слишком велика для одной операции');return false;}
 if(presetSheetState&&(payload?.characterId===presetSheetState.data.sheet.characterId||payload?.action?.characterId===presetSheetState.data.sheet.characterId)){toast('Игровые команды недоступны для шаблона');return false;}if(stopped||!outbox){diag('warn','command.not_queued',{operation:type,reason:stopped?'recovery_stopped':'outbox_unavailable'});return false;}if(CONTENT_COMMANDS.has(type)){if(!sceneID){diag('warn','command.not_queued',{operation:type,reason:'scene_unavailable'});return false;}payload={...payload,sceneId:sceneID};}if(state&&(type==='roll'||type==='initiativeUpdate'||type==='npcRouteSet'||type==='npcRouteStop'))payload={...payload,previewRevision:state.previewRevision||0};try{outbox.enqueue(type,payload);return true;}catch(e){fatal('Не удалось сохранить команду в браузере. Изменение не отправлено','outbox.write_failed',e);return false;}}
function queueTransform(type,payload){if(campaign?.simulation?.paused)return false;if(stopped||!positionOutbox||!state?.scene?.id){diag('warn','command.not_queued',{operation:type,reason:stopped?'recovery_stopped':!positionOutbox?'outbox_unavailable':'scene_unavailable'});return false;}try{positionOutbox.enqueue(type,{...payload,sceneId:state.scene.id,battleContext:state.battleContext});return true;}catch(e){fatal('Не удалось сохранить положение в браузере. Изменение не отправлено','outbox.write_failed',e);return false;}}
function queuePosition(payload){return queueTransform('final',{...payload,previewRevision:state?.previewRevision||0});}
let campaignSnapshotTimer;
let credentials, state, campaign, desiredSceneID='', socket, reconnectTimer, selected, selectedElement, selectedTransition='', transitionDraft=null, transitionCursor=null, walkableTool='', renderBoundsTool='', currentFloorID='', pendingActiveFocus='', confirmedActiveTokenID='', confirmedFloorID='', pendingActiveSwitch=null, drag, outbox, positionOutbox, commandTimer, positionCommandTimer, saveRetry, positionSaveRetry, outboxNeedsResume=true, preferredPlayerPreview=false, previewSwitchPending=null, previewSwitchTimer=null,showCharacterIDs=false; const drafts=new Drafts();
const selectedAssets=new Set();let assetClipboard=null,assetAreaTool=false;
let resourceDefinitionRegistry=null,actionDefinitionRegistry=null;const characterDrafts=new Drafts(),characterStatTimers=new Map(),pendingNewStats=new Set(),confirmedMechanicalEdits=new Set();let characterWatchReason='';
const characterWatch=new CharacterWatch(value=>send(value.type==='characterWatch'?{...value,playerDetails}:value),onCharacterWatchChange,onCharacterTraceResponse);let characterWatchNeedsResume=true,characterCatalogSession='';
let presetSheetState=null,presetSheetRequest=0,directSheetID='',bestiary=null;
const sheetSnapshot=()=>presetSheetState?.data.sheet||characterWatch.snapshot;
async function loadCharacterCatalogPage(kind,cursor){const query=new URLSearchParams({session:credentials.session,kind,limit:'50'});if(cursor)query.set('cursor',cursor);const response=await diagnosticFetch(`/api/characters?${query}`,{headers:campaignHeaders()});if(!response.ok)throw new Error(await response.text());return response.json();}
const characterCatalog=new CharacterCatalog(loadCharacterCatalogPage,()=>{renderTokenCreateOptions();renderCharacterPanel();});
// Allow for the active roll, the queue, and time for projections and effects after each roll.
const maxQueuedPresentationMs=(MAX_PENDING_ANIMATIONS+1)*(ROLL_ANIMATION_TIMEOUT_MS+3000);
const actionVisualGate=new ActionVisualGate({holdMs:maxQueuedPresentationMs}),impactGate=new ActionVisualGate({holdMs:maxQueuedPresentationMs});
const objectReactionGate=new ObjectReactionGate({expiryMs:maxQueuedPresentationMs}),actionPresentation=new ActionPresentationReady();
const finishedActionPresentation=new ActionPresentationReady({fallbackMs:maxQueuedPresentationMs});
function clearActionPresentation(){actionPresentation.clear();finishedActionPresentation.clear();}
function showActionNotification(message,afterRollId){
 if(!afterRollId){toast(message);return;}
 finishedActionPresentation.wait(afterRollId).then(ready=>{if(ready)toast(message);});
}
const actionImpacts=new ActionImpacts(),areaBursts=new AreaBursts();
const actionTraceJournal=new ActionTraceJournal(document.body,command=>send(command));
$('technicalLogGMTrace').onclick=()=>{if(!isEditorView()||!actionTraceJournal.enabled||actionTraceJournal.sceneId!==state?.scene?.id)return;const entry=actionTraceJournal.events.get(actionTraceJournal.selected);if(!entry){toast('Нет выбранной трассировки действия');return;}const url=URL.createObjectURL(new Blob(['ATLAS GM action trace (private)\n',JSON.stringify(entry,null,2)],{type:'text/plain;charset=utf-8'}));const a=document.createElement('a');a.href=url;a.download='atlas-gm-action-trace.txt';a.click();setTimeout(()=>URL.revokeObjectURL(url),1000);};
window.addEventListener('atlas-diagnostic-export',()=>journal.setContext({...journal.context,campaign:credentials?.session,scene:state?.scene?.id,role:isEditorView()?'gm':'player',revision:state?.revision,registry_revision:campaign?.registryRevision,character_revision:campaign?.characterRevision,
 preview:!!state?.playerPreview,published:state?.scene?.published,region:!!state?.region,
 socket_open:socket?.readyState===WebSocket.OPEN,online:navigator.onLine,asset_failures:failures.size,
 elements:Object.keys(state?.elements||{}).length,...fogOfWar.diagnostics(state,performance.now())}));
const playerDetailsToggle=document.createElement('button');playerDetailsToggle.type='button';playerDetailsToggle.className='subtle';playerDetailsToggle.id='playerDetailsToggle';playerDetailsToggle.textContent='Подробности';playerDetailsToggle.title='Подробный режим: формулы и технические названия';playerDetailsToggle.hidden=true;playerDetailsToggle.setAttribute('aria-pressed','false');
$('interfaceAccentToggle').before(playerDetailsToggle);
playerDetailsToggle.onclick=()=>{
 if(!state?.scene?.id||isGM(state.you))return;
 const enabled=!playerDetails;if(!send({type:'playerDetails',sceneId:state.scene.id,playerDetails:enabled}))return;
 playerDetails=enabled;
 actionReferencePanel.close();effectReferencePanel.close();characterTracePanel.close(true);hideStatInspection();
 renderInteractionMode();renderCharacterPanel();dice.refreshPresentation();
 if(characterWatch.characterId)characterWatch.resync();
};
const displayUpdateSeq=new Map(),combatHudUpdateSeq={received:0,applied:0};
let areaUpdateReceived=0,areaUpdateApplied=0;
const diceAnimator=new DiceAnimator({createRenderer:()=>new DiceRendererAdapter(),waitForAction:id=>finishedActionPresentation.wait(id),onError:error=>{diag('warn','dice.renderer_failed',{...failureMetadata(error),reason:error.message==='WebGL context lost'?'webgl_context_lost':error.name==='DiceOutcomeMismatchError'?'outcome_mismatch':error.name==='AbortError'?'aborted':/timed out/.test(error.message)?'animation_timeout':failureMetadata(error).reason});toast(`3D-анимация кубиков недоступна: ${error.message}`);},onFinished:(event,animated)=>dice.finishAnimation(event,animated)});
const dice=new DiceRuntime(createDicePanel(),{openTrace:{available:id=>actionTraceJournal.enabled&&actionTraceJournal.events.has(id),open:id=>actionTraceJournal.openEntry(id,dice.events.find(row=>row.id===id)?.messages)},queue:queueCommand,getCharacterId:()=>navigationToken(selected)?.characterInstanceId||'',toast,animator:diceAnimator,formatChangeField:field=>detailedRules()?field:humanTargetName(field,characterWatch.snapshot),onActionQueued:id=>{actionVisualGate.hold(id);impactGate.hold(id);},onBeforeActionPresented:async (id,afterRollId)=>{
 const generation=actionPresentation.generation;
 if(afterRollId&&!await finishedActionPresentation.wait(afterRollId))return false;
 const ids=Array.isArray(id)?id:[id];
 const ready=await Promise.all(ids.map(actionId=>actionPresentation.wait(actionId)));
 if(!ready.every(Boolean)||generation!==actionPresentation.generation)return false;
 if(ids.length===1)impactGate.presentNow(ids[0]);
 else{
  const shotGapMs=100;
  let start=performance.now();
  for(const actionId of ids){
   impactGate.presentNow(actionId,{start});
   start+=actionImpacts.timeUntilHit(actionId,start)+shotGapMs;
  }
 }
 const complete=await Promise.all(ids.map(async actionId=>{
  const flight=actionImpacts.timeUntilHit(actionId,performance.now());
  if(flight>0&&!await actionPresentation.delay(flight)||generation!==actionPresentation.generation)return false;
  actionVisualGate.presentNow(actionId);
  const now=performance.now(),remaining=Math.max(actionImpacts.remaining(actionId,now),areaBursts.remaining(actionId,now));
  return remaining<=0||await actionPresentation.delay(remaining);
 }));
 return complete.every(Boolean)&&generation===actionPresentation.generation;
},onActionPresented:id=>{finishedActionPresentation.ready(id);if(journal.enabled('debug','action'))diag('debug','action.presented',{execution:id,scene:state?.scene?.id});objectReactionGate.present(id);}});
const journalHistoryButton=document.createElement('button');journalHistoryButton.type='button';journalHistoryButton.className='subtle journal-history-more';journalHistoryButton.textContent='Более ранние действия';journalHistoryButton.hidden=true;dice.root.diceUI.journal.append(journalHistoryButton);journalHistoryButton.onclick=()=>{actionTraceJournal.loadMore();updateJournalHistoryButton();};
function updateJournalHistoryButton(){journalHistoryButton.hidden=!actionTraceJournal.enabled||!actionTraceJournal.hasMore||actionTraceJournal.events.size>=500;journalHistoryButton.disabled=actionTraceJournal.loading;}

let actionGeneration=null;
dice.markCheck=event=>actionProgressPanel.rollHUD.markResult(event);
const actionProgressPanel=new ActionProgressPanel($('stage'),{
 distanceUnit:()=>settingsOf(state).unit,
 rollHUD:new RollHUD(document.body,async(id,signal)=>{
  const token=state?.tokens?.[id];
  const key=token&&avatarKey(token.asset||state.tokenListAvatars?.[id],token.appearance);
  return key?loadDefinitionAvatar(key,signal,true):null;
 },()=>{dirty=true;}),
 inlineRoots:()=>{
  const roots=inventoryDrawer.hidden?[$('characterPanel')]:[inventoryDrawer,$('characterPanel')];
  if(workspaceMenus?.shortcuts.execution.childElementCount)roots.push(workspaceMenus.shortcuts.execution);
  return roots;
 },
 submit:(sceneId,actionStep,progress)=>{
  if(state?.scene.id!==sceneId||previewSwitchPending||state.playerPreview&&pendingActiveSwitch)return false;
  const previewRevision=state.previewRevision||0;
  if(progress?.movementReply){
   const {id,version,step}=progress.movementReply;
   return queueCommand('maneuverAnswer',{sceneId,previewRevision,maneuverAnswer:{id,version,step,input:actionStep}});
  }
  if(progress?.maneuver){
   const {executionId:id,version,stepId:step,choiceId:choice,cancel}=actionStep;
   return queueCommand('maneuverAnswer',{sceneId,previewRevision,maneuverAnswer:{id,version,step,choice,cancel}});
  }
  return actionGeneration!==null&&queueCommand('actionExecute',{sceneId,actionGeneration,actionStep,previewRevision});
 },
 pickTarget:(sceneId,progress,candidate,intent)=>{
  if(state?.scene.id!==sceneId||previewSwitchPending||state.playerPreview&&pendingActiveSwitch)return;
  const actorTokenId=progress.actorTokenId||actionActorToken({characterId:progress.characterId})?.id;
  const local={characterId:progress.characterId,actorTokenId,workflowId:progress.id,workflowVersion:progress.version};
  if(candidate.spatial&&!navigationToken(local.actorTokenId)){toast('Токен исполнителя недоступен');return;}
  mapTools.deactivate();
  if(actionTargetPicker.open(sceneId,local,candidate.selector,{
   required:true,spatial:candidate.spatial,policy:candidate.policy,modeName:candidate.name,areaTargets:candidate.areaTargets,
   submit:(sceneId,chosen)=>{
    if(actionProgressPanel.isPending(progress.id))return false;
    const {target,targetTokenId,point}=chosen;
    const sent=actionProgressPanel.submit(sceneId,{...intent,target,targetTokenId,point,...(candidate.spatial?{actorTokenId}:{})});
    if(sent)actionProgressPanel.render();
    return sent;
   },
  }))canvas.focus();
 },
 cancelPreparation:(sceneId,cancelId)=>state?.scene.id===sceneId&&queueCommand('cancelReaction',{sceneId,previewRevision:state.previewRevision||0,preparation:{cancelId}}),
 isPending:executionId=>!!outbox?.data.queue.some(command=>command.actionStep?.executionId===executionId||command.maneuverAnswer?.id===executionId||command.preparation?.cancelId===executionId),
 isStarting:action=>!!outbox?.data.queue.some(({action:queued})=>queued&&queued.characterId===action.characterId&&queued.actionId===action.actionId&&(queued.sourceId||'')===(action.sourceId||'')),
 notify:showActionNotification,
});
function enqueueAction(sceneId,action,firstRollId){
 const previewBlocked=!previewActionAllowed(state,action.actorTokenId,previewSwitchPending,pendingActiveSwitch);
 if(state?.scene.id!==sceneId||previewBlocked||actionGeneration===null){diag('warn','action.not_queued',{scene:sceneId,actor:action.characterId,action:action.actionId,reason:state?.scene.id!==sceneId?'scene_changed':previewBlocked?'preview_context':'generation_unavailable'});return false;}
 if(outbox.data.queue.some(command=>command.type==='actionExecute'&&command.sceneId===sceneId&&sameValue(command.action,action))){if(journal.enabled('info'))diag('info','action.duplicate_pending',{scene:sceneId,actor:action.characterId,action:action.actionId,outcome:'duplicate'});return true;}
 const ok=queueCommand('actionExecute',{sceneId,actionGeneration,action,previewRevision:state.previewRevision||0});
 if(ok&&npcManager.report.active)npcManager.report.event('Действие поставлено в очередь');
 if(ok){const preview=characterWatch.snapshot?actionPreviewForSource(characterWatch.snapshot,action.actionId,action.sourceId):undefined;dice.noteActionPreview(action.characterId,action.actionId,action.sourceId||'',preview);
  const queued=outbox.data.queue.at(-1);
  if(queued?.action===action)actionProgressPanel.armFirstRoll(queued,firstRollId);
  actionProgressPanel.render();
 }
 return ok;
}
let targetHover=null;
const actionTargetPicker=new ActionTargetPicker(enqueueAction,toast);
let nextActionAdmission=0;
const objectMasks=new ObjectMasks(),assignmentMasks=new ObjectMasks(4*1024*1024,256,true);let hoveredObject='';
const objectContext=()=>state?.scene?.id||'';
async function readSceneObject(scene,id){const query=new URLSearchParams({session:credentials.session,scene,id});const res=await diagnosticFetch(`/api/scene/object?${query}`,{headers:campaignHeaders(),cache:'no-store'});if(!res.ok)throw Error(await res.text());return res.json();}
async function uploadObjectImage(scene,file){if(file.size>UPLOAD_LIMIT_BYTES)throw Error('Размер файла не должен превышать 256 МиБ');const controller=new AbortController();uploadControllers.add(controller);try{const query=new URLSearchParams({session:credentials.session,scene,kind:'scene',objectMedia:'1',name:file.name});return await api(`/api/upload?${query}`,file,true,controller.signal);}finally{uploadControllers.delete(controller);}}
async function fetchObjectImagePart(media,file,signal){const query=new URLSearchParams({session:credentials.session,scene:objectContext()});if(media.editor)query.set('objectEditor','1');else if(!media.sheet)query.set('objectGrant',media.grant||'');const res=await diagnosticFetch(`/api/asset/${encodeURIComponent(media.asset.id)}/${file}?${query}`,{headers:campaignHeaders(),signal,cache:'no-store'});if(!res.ok)throw Error('Изображение недоступно');return res.blob();}
function previewSceneObject(element,assets){if(!isEditorView())return;const old=state.elements?.[element.id],catalog=state.elementCatalog?.[element.id],interaction={disabled:!!element.interaction?.disabled,availableActions:Object.entries(element.interaction?.reactions||{}).filter(([,r])=>r.any?.text?.trim()||r.any?.imageAssetId||Object.keys(r.conditions||{}).length||Object.values(r.outcomes||{}).some(m=>m.text?.trim()||m.imageAssetId)).map(([id])=>id)};if(old){if(assets[element.assetId])state.assets[element.assetId]=assets[element.assetId];state.elements[element.id]={...old,name:element.name,assetId:element.assetId,interaction};sceneRenderIndex.elementChanged(old,state.elements[element.id]);if(old.assetId!==element.assetId)pruneAssetMetadata(old.assetId);}if(catalog){state.elementCatalog[element.id]={...catalog,name:element.name,interaction};state._catalogVersion=(state._catalogVersion||0)+1;}renderPanels();dirty=true;}
async function saveSceneObject(scene,id,properties){const query=new URLSearchParams({session:credentials.session,scene,id});return api(`/api/scene/object?${query}`,properties);}
const objectEditor=new SceneObjectEditor({read:readSceneObject,pick:options=>mediaLibrary.openPicker(options),fetchPart:fetchObjectImagePart,context:objectContext,toast,optimistic:previewSceneObject,save:saveSceneObject});
const objectPresentation=new ObjectPresentation({
 send,context:objectContext,fetchPart:fetchObjectImagePart,toast,
 characterAvatarKey:id=>{const token=state?.tokens?.[id];return avatarKey(token?.asset,token?.appearance);},
 characterAvatarDetails:id=>settingsCenter?.avatarDetails&&isEditorView()?tokenAvatarDetails(state.tokens?.[id]):null,
 loadAvatar:(key,signal)=>loadDefinitionAvatar(key,signal,true),
 onHover:id=>{if(hoveredObject!==id){hoveredObject=id;dirty=true;}}
});
const characterAvatarMedia=new ArtworkImage($('characterAvatar'),
 (source,signal)=>source instanceof Blob?source:loadDefinitionAvatar(source,signal),
 ()=>{$('characterAvatarEmpty').hidden=true;},true);
const characterArtwork=new CharacterArtwork({head:characterPanel.querySelector('.character-head'),avatar:characterAvatarFrame,
 pick:pickCharacterArtwork,cancelPick:()=>{if(mediaLibrary.picker)mediaLibrary.finishPicker(null);},
 identity:characterArtworkIdentity,loadAvatar:loadDefinitionAvatar,onClose:scheduleCharacterEdit,
 context:()=>credentials&&state?.you?.id?`${credentials.session}/${state.you.id}`:'',
 load:(id,signal)=>fetchObjectImagePart({asset:{id},sheet:true},'artwork.png',signal),
 save:async(characterId,{avatar,resetAvatar,portrait},signal)=>{
  const propagate=bestiary.actions.inCollection(characterId);
  if(propagate&&!await bestiary.actions.confirmChanges(characterId,16))return false;
  signal.throwIfAborted();
  const avatarAssetId=avatar instanceof File?await uploadCharacterArtwork(characterId,avatar,signal):avatar;
  const assetId=portrait instanceof File?await uploadCharacterArtwork(characterId,portrait,signal):portrait;
  await mediaRequest('/character-artwork',{characterId,assetId,keepImage:portrait===undefined,avatarAssetId,resetAvatar,propagate},signal);
  return true;
 },toast});
installAppearance({
 trigger:$('interfaceAccentToggle'),
 animationSetting:dice.animation.closest('label'),
 rpgOptions,rpgSettings,saveControlPreference,
 redraw:()=>{dirty=true;}
});
const headerMenus=[$('campaignMenu'),$('profileMenu')];
for(const menu of headerMenus){
 const summary=menu.querySelector('summary');
 menu.addEventListener('click',e=>{
  if(e.target.closest('summary')===summary){for(const other of headerMenus)if(other!==menu)other.open=false;}
  if(e.target.closest('button')){if(menu.contains(document.activeElement))summary.focus();menu.open=false;}
 });
}
document.addEventListener('click',e=>{for(const menu of headerMenus)if(menu.open&&!menu.contains(e.target))menu.open=false;});
const helpDialog=$('helpDialog');
$('railHelp').onclick=()=>helpDialog.showModal();
$('profileHelp').onclick=()=>{$('profileMenu').querySelector('summary').focus();helpDialog.showModal();};
$('helpClose').onclick=()=>helpDialog.close();
function openObjectEditor(id,enable=false){if(isEditorView())objectEditor.open(id,enable);}

function syncPreparationHUD(){
 const hud=mapTools.combatHUD,request=actionTargetPicker.request,p=request?.preparation;
 const banner=actionTargetPicker.banner,host=p?hud.side:$('stage');
 if(banner.parentElement!==host){if(p){host.prepend(banner);hud.collapse(false);hud.stopIntro();}else host.append(banner);}
 const quote=p?preparationQuoteForRadius(p.quotes,p.selectedRadius??null):null;
 hud.setPreparationPreview(p&&request.action.actorTokenId===state?.initiative?.active?preparationResourcePreview(quote,p.reserve,request.action.modeId):[]);
}
actionTargetPicker.onChange=keepHover=>{if(!keepHover)targetHover=null;dirty=true;syncPreparationHUD();};
actionTargetPicker.onPreparationChange=(action)=>{
 syncPreparationHUD();
 if(sheetSnapshot()?.characterId!==action.characterId)return;
 for(const row of document.querySelectorAll('.character-source-roll[data-prepared-action]')){
  if(row.dataset.actionId===action.actionId&&row.dataset.sourceId===(action.sourceId||''))row.refreshReactionCard?.();
 }
};
function refreshCharacterCatalog(){if(!credentials||!isGM(state?.you||campaign?.you))return Promise.resolve();return characterCatalog.reload().catch(error=>toast(error.message));}
async function loadDefinitions(){const query=new URLSearchParams({session:credentials.session});const response=await diagnosticFetch(`/api/definitions?${query}`,{headers:campaignHeaders()});if(!response.ok)throw new Error(await response.text());return response.json();}
const inventoryCreator=createInventoryCreator({
 loadCatalog:loadDefinitions,
 editDefinition:(kind,id,options)=>openMechanicEditor(kind,id,options),
 submit:(type,payload)=>{
  if(presetSheetState){
   const d=characterEditSession;if(!d?.presetBase||d.saving||d.characterId!==payload.characterId||type!=='characterItemAdd')return 0;
   for(const {objectId,itemCount} of payload.itemGrants||[payload]){
    for(let i=0;i<itemCount;i++)d.inventory.push({id:`item_${crypto.randomUUID?.()||Date.now().toString(36)+Math.random().toString(36).slice(2)}`,objectId,equipped:!!payload.equipped});
   }
   queueMicrotask(()=>{inventoryCreator.handleCompleted({seq:-1,type,...payload},null);renderCharacterPanel();});return -1;
  }
  if(!isEditorView()||characterEditSession||characterWatch.snapshot?.characterId!==payload.characterId)return 0;
  const result=queueConfigured(type,payload,2);
  return result instanceof Promise?result.then(ok=>ok?outbox.data.seq:0):result?outbox.data.seq:0;
 },
 pickArtwork:async()=> (await mediaLibrary.openPicker({title:'Изображение предмета',variant:'artwork.png'}))?.asset?.id,
 artworkPreview:(id,entry,scope='item-editor',fallback='item.gear')=>sheetThumbnail(id,scope,entry,fallback),
 releaseArtwork:(scope='item-editor')=>releaseSheetThumbs(scope),
 toast
});
async function downloadDefinitionsFile(endpoint, filename, params={}){
 const query=new URLSearchParams({session:credentials.session,...params});const response=await diagnosticFetch(`${endpoint}?${query}`,{headers:campaignHeaders()});
 if(!response.ok)throw new Error(await response.text());const blob=await response.blob(),url=URL.createObjectURL(blob),link=document.createElement('a');
 link.href=url;link.download=filename;document.body.append(link);link.click();link.remove();setTimeout(()=>URL.revokeObjectURL(url),0);
}
async function uploadPresetAvatar(presetID,file){const query=new URLSearchParams({session:credentials.session,kind:'avatar',presetId:presetID,filename:file.name});return api(`/api/upload?${query}`,file,true);}
async function loadDefinitionAvatar(assetID,signal,sceneView=false){
 if(assetID.startsWith('{'))return generatedAvatar(assetID,signal);
 const response=await diagnosticFetch(avatarPath(assetID,sceneView),{headers:campaignHeaders(),signal});if(!response.ok)throw new Error(`Avatar: HTTP ${response.status}`);return response.blob();}
async function presetAPI(path,body){
 const query=new URLSearchParams({session:credentials.session}),join=path.includes('?')?'&':'?',response=await diagnosticFetch(`${path}${join}${query}`,{method:body?'POST':'GET',headers:{...campaignHeaders(),...(body?{'Content-Type':'application/json'}:{})},body:body?JSON.stringify(body):undefined});
 if(!response.ok)throw new Error(await response.text());return response.json();
}
const mechanicEditor=new MechanicEditor({request:presetAPI,allowed:isEditorView,toast});
function openMechanicEditor(kind,id,options){if(isEditorView())return mechanicEditor.open(kind,id,options);}
async function uploadSharedMedia(file){const query=new URLSearchParams({session:credentials.session,filename:file.name});return api(`/api/definitions/ruleset/media/upload?${query}`,file,true);}
const mediaTransport={upload:uploadSharedMedia,list:()=>presetAPI('/api/definitions/ruleset/media/assets'),path:async(filename,used)=>{const query=new URLSearchParams({filename});for(const path of used)query.append('used',path);return(await presetAPI(`/api/definitions/ruleset/media/path?${query}`)).path;}};
async function requestPortableImport(operation,file,options,preview=null,draft=null){
 const query=new URLSearchParams({session:credentials.session});const body=new FormData();
 body.set('file',file);body.set('options',JSON.stringify(options));
 if(draft)body.set('draft',JSON.stringify(draft));
 if(preview){body.set('digest',preview.digest);body.set('registryRevision',String(preview.registryRevision));body.set('characterRevision',String(preview.characterRevision));body.set('campaignRevision',String(preview.campaignRevision));body.set('libraryRevision',String(preview.libraryRevision));body.set('optionsDigest',preview.optionsDigest);}
 if(preview?.replacementImpact?.digest)body.set('impactDigest',preview.replacementImpact.digest);
 const response=await diagnosticFetch(`/api/definitions/package/${operation}?${query}`,{method:'POST',headers:campaignHeaders(),body});
 if(!response.ok)throw new Error(await response.text());return response.json();
}
const definitionDocuments={previewImport:(file,options,draft)=>requestPortableImport('preview',file,options,null,draft),applyImport:(file,options,preview,draft)=>requestPortableImport('apply',file,options,preview,draft),currentFile:async name=>{const query=new URLSearchParams({session:credentials.session,path:name});const response=await diagnosticFetch(`/api/library/file/download?${query}`,{headers:campaignHeaders()});if(!response.ok)throw new Error(await response.text());return response.text();}};
const libraryTransport={
  list:()=>presetAPI('/api/library'),
  inspect:path=>presetAPI('/api/library/inspect?path='+encodeURIComponent(path)),
  operate:async command=>{const query=new URLSearchParams({session:credentials.session});const response=await diagnosticFetch(`/api/library/operation?${query}`,{method:'POST',headers:{...campaignHeaders(),'Content-Type':'application/json'},body:JSON.stringify(command)});if(!response.ok){const error=new Error(await response.text());error.status=response.status;throw error;}return response.json();},
  download:path=>downloadDefinitionsFile('/api/library/file/download',path.split('/').at(-1),{path}),
  thumbnail:(id,signal)=>loadRulesetMediaThumbnail(id,signal),
  exportCampaign:()=>$('campaignExport').click(),
  previewImport:definitionDocuments.previewImport,
  inventoryImport:file=>requestPortableImport('inventory',file,{mode:'selected'}),
  applyImport:definitionDocuments.applyImport,
  openCharacter:id=>{const tokenID=Object.keys(state?.tokenCatalog||state?.tokens||{}).find(key=>navigationToken(key)?.characterInstanceId===id);if(tokenID){if(settingsCenter.close())select(tokenID);}else toast('Для открытия чарлиста персонаж должен находиться на текущей сцене');},
};
const definitionsEditor=new DefinitionsEditor($('definitionsMount'),{load:loadDefinitions,queue:queueCommand,getCharacter:()=>characterWatch.snapshot,toast,documents:definitionDocuments,uploadPresetAvatar,loadAvatar:loadDefinitionAvatar,mediaTransport,libraryTransport:campaignExplorer(libraryTransport,mediaRequest,()=>state?.scene.id,(files,dest)=>mediaLibrary.importRaw(files,dest)),openPreset:id=>{if(settingsCenter.close())openPresetSheet(id);}});
async function loadRulesetMediaThumbnail(assetID,signal){const query=new URLSearchParams({session:credentials.session}),response=await diagnosticFetch(`/api/definitions/ruleset/media/asset/${encodeURIComponent(assetID)}?${query}`,{headers:campaignHeaders(),signal});if(!response.ok)throw new Error('Изображение недоступно');return response.blob();}
$('characterLinkSection').append($('editCharacterPreset'));
$('editCharacterPreset').onclick=()=>{const id=sheetSnapshot()?.instance?.presetId;if(id)openPresetSheet(id);};
function installPresetSheetData(data){data.sheet.presetMode=true;return data;}
async function openPresetSheet(id,fromBestiary=false,floating=false){
 if(!isEditorView()||!id)return;
 if(!state?.scene?.id){toast('Откройте сцену для редактирования шаблона');return;}
 if(!confirmLeaveEdit(()=>openPresetSheet(id,fromBestiary,floating)))return;
 const request=++presetSheetRequest,context=credentials.session,scene=state.scene.id;
 try{
  const data=await presetAPI(`/api/definitions/preset?id=${encodeURIComponent(id)}`);
  if(request!==presetSheetRequest||credentials?.session!==context||state?.scene?.id!==scene||!isEditorView())return;
  if(!data.sheet)throw Error('Для редактора шаблона нужен актуальный TOML Ruleset');
  if(!confirmLeaveEdit(()=>openPresetSheet(id,fromBestiary,floating)))return;
  closeTokenCreatePanel();if(!mediaLibrary.picker)mediaLibrary.closePanel();
  // Keep the actual selection and watch for Back. Do not select or register
  // the synthetic preview as a token or a live character.
  presetSheetState={id,data:installPresetSheetData(data),remoteRevision:data.registryRevision};
  characterDisplayedID='';characterTracePanel.close(true);actionTargetPicker.close();
  updateInspectorState();openCharacterEdit();showBestiarySheet(fromBestiary&&floating);
 }catch(error){if(request===presetSheetRequest)toast(error.message);}
}
function closePresetSheetNow(){
 ++presetSheetRequest;
 if(!presetSheetState)return;
 presetSheetState=null;
 if(characterEditSession)releaseEditSession();
 sheetEdit=false;characterDisplayedID='';characterSettingsOpen=false;characterArtwork.reset();closeInventoryDrawer();inventoryCreator.close();
}
function closePresetSheet(){if(!confirmLeaveEdit(closePresetSheet))return;closePresetSheetNow();fillProperties();fillElementProperties();fillTransitionProperties();}
async function presetRegistryChanged(revision){
 const current=presetSheetState;if(!current||revision<=current.data.registryRevision)return;
 current.remoteRevision=Math.max(current.remoteRevision,revision);
 const d=characterEditSession;
 if(d?.saving)return; // save response carries the committed revision
 if(d&&(characterEditHasChanges()||d.invalid.size)){d.conflict=true;updateEditButtons();return;}
 try{
  const data=await presetAPI(`/api/definitions/preset?id=${encodeURIComponent(current.id)}`);
  if(presetSheetState!==current||data.registryRevision<current.remoteRevision)return;
  if(characterEditSession&&(characterEditHasChanges()||characterEditSession.invalid.size)){characterEditSession.conflict=true;updateEditButtons();return;}
  current.data=installPresetSheetData(data);if(characterEditSession)characterEditSession=makeCharacterEdit(data.sheet);
  renderCharacterPanel();
 }catch(error){if(presetSheetState===current){closePresetSheetNow();updateInspectorState();toast(error.message);}}
}
const tokenEffectModes=[['temporary','Только временные'],['all','Все активные'],['off','Не отображать']];
const tokenEffectPreference='atlas-map-token-effects-v1',tokenEffectSelects=[],tokenEffectBadges=[];
let tokenEffectMode='temporary';
try{const saved=localStorage.getItem(tokenEffectPreference);if(tokenEffectModes.some(([mode])=>mode===saved))tokenEffectMode=saved;}catch{}
function createTokenEffectControl(){
 const label=document.createElement('label'),select=document.createElement('select');
 label.className='token-effect-display-setting';label.append('Эффекты над токенами',select);
 for(const [mode,title] of tokenEffectModes)select.add(new Option(title,mode));
 select.value=tokenEffectMode;tokenEffectSelects.push(select);
 select.onchange=()=>{
  tokenEffectMode=select.value;
  try{localStorage.setItem(tokenEffectPreference,tokenEffectMode);}catch{}
  for(const control of tokenEffectSelects)control.value=tokenEffectMode;
  refreshPresentationPointer(objectPresentation.alt);dirty=true;
 };
 return label;
}
const resourceEditorMount=document.createElement('div');
resourceEditorMount.className='native-mount campaign-settings-resources';
const combatSettingsView=document.createElement('section');
combatSettingsView.className='native-mount campaign-settings-combat';
const visionDiagnosticsView=document.createElement('section');
visionDiagnosticsView.hidden=true;
$('workspaceDialog').after(visionDiagnosticsView);
function acceptVisionVisual(config,revision){
 if(!config||!Number.isFinite(revision)||revision<visionVisualRevision)return;
 const maskChanged=visionVisual.softEdges!==config.softEdges||visionVisual.revealMs!==config.revealMs,changed=maskChanged||visionVisual.entityFade!==config.entityFade||visionVisual.combatMoveMs!==config.combatMoveMs||visionVisual.angleOverride!==config.angleOverride||visionVisual.shapeMode!==config.shapeMode||visionVisual.nearRadius!==config.nearRadius||visionVisual.shapeOffset!==config.shapeOffset;
 const memoryChanged=!!visionVisual.memoryDisabled!==!!config.memoryDisabled;
 const conesChanged=!!visionVisual.playerConesDisabled!==!!config.playerConesDisabled;
 if(memoryChanged){visionMemory.clear();maneuverSight.cancel(false);dirty=true;}
 visionVisualRevision=revision;visionVisual={...DEFAULT_VISION_VISUAL,...config};
 if(campaign)campaign.visionVisual=visionVisual;if(state)state.visionVisual=visionVisual;
 if(!visionVisual.entityFade)entityReveals.clear();
 if(maskChanged)visionMask.polish.invalidate();if(changed)dirty=true;
 if(conesChanged&&state){mapTools.syncVisionCones();dirty=true;}
 if(changed||memoryChanged||conesChanged)settingsCenter?.refresh('vision','combat');
}
async function saveVisual(config){
 const session=credentials.session,result=await api('/api/campaign/vision-visual?'+new URLSearchParams({session}),config);
 if(credentials?.session===session)acceptVisionVisual(result.visionVisual,result.campaignRevision);
}
async function saveGlow(config){
 const session=credentials.session,g=await api('/api/scene/object/glow?'+new URLSearchParams({session}),config);
 if(credentials?.session!==session)return;
 if(state)state.objectGlow=g;if(campaign)campaign.objectGlow=g;dirty=true;
}
const resourceOverlayEditor=new ResourceOverlayEditor(resourceEditorMount,{
 save:resourceOverlays=>queueCommand('resourceOverlayConfigSet',{resourceOverlays}),
 pending:()=>outbox?.data.queue.findLast(c=>c.type==='resourceOverlayConfigSet')?.resourceOverlays
});
$('homeRulesetOpen').onclick=()=>settingsCenter.open('rules');
const elementDrafts=new Drafts(),transitionPropertyDrafts=new Drafts(),FORM_AUTOSAVE_DELAY=650;let tokenAutosaveTimer,elementAutosaveTimer;
function commandAlreadyQueued(box,type,id,field,value){return !!box?.data.queue.some(command=>command.type===type&&(command.token?.id===id||command.element?.id===id)&&Object.hasOwn(command.properties||command.elementProperties||command.element?.transform||{},field)&&sameValue((command.properties||command.elementProperties||command.element.transform)[field],value));}
function tokenFieldValue(id){return id==='tokenHidden'?$(id).checked:Number($(id).value);}
function rememberTokenField(id,field){if(!selected)return;drafts.set(selected,field,tokenFieldValue(id));}
function commitTokenProperties(id=selected){clearTimeout(tokenAutosaveTimer);tokenAutosaveTimer=null;const source=navigationToken(id);if(!source||!isEditorView()||!$('properties').checkValidity())return;const draft={...drafts.get(id)},properties={},unchanged={};for(const [field,value] of Object.entries(draft)){if(sameValue(source[field],value))unchanged[field]=value;else if(!commandAlreadyQueued(outbox,'properties',id,field,value))properties[field]=value;}if(Object.keys(unchanged).length)drafts.confirm(id,unchanged);if(Object.keys(properties).length)queueCommand('properties',{token:{id},properties});else if(id===selected)fillProperties();}
function scheduleTokenProperties(id=selected){clearTimeout(tokenAutosaveTimer);tokenAutosaveTimer=setTimeout(()=>commitTokenProperties(id),FORM_AUTOSAVE_DELAY);}
for(const [id,field] of [['tokenSize','size'],['tokenOpacity','opacity'],['tokenHidden','hidden']]){
  const control=$(id);if(field==='size'){control.min=MIN_TOKEN_SIZE;control.max=MAX_TOKEN_SIZE;}control.addEventListener('input',()=>{rememberTokenField(id,field);if(control.type==='text'||control.type==='number')scheduleTokenProperties();});control.addEventListener('change',()=>{rememberTokenField(id,field);commitTokenProperties();});control.addEventListener('blur',()=>commitTokenProperties());
}
const uploadControllers=new Set();
const scenes=new ScenesRuntime({
 homeAdd:$('homeSceneAdd'),home:$('campaignHome'),workspace:$('workspace'),
 campaignMenu:$('campaignMenu'),campaignScenes:$('campaignScenes'),
 campaignMembers:$('campaignMembers'),sceneLocation:$('sceneLocation'),sceneMenu:$('sceneMenu'),sceneMenuList:$('sceneMenuList'),
 cards:$('sceneCards'),tools:$('atlasSceneTools'),
 status:$('sceneLoadStatus'),campaignName:$('campaignName'),sceneTabs:$('sceneTabs')
},{open:openScene,home:goCampaignHome,queue:queueCommand,edit:editSceneCard,
  access:()=>credentials,changed:context=>lobby.sceneOpened(credentials,context)});
let transitionsOpen=false,selectedTransitionKey='';
const transitionsPanel=new TransitionsPanel($('transitionsPanel'),{focus:focusTransitionPoint,update:updateTransition,create:beginTransition,creators:$('transitionCreators'),setVisibility:setTransitionsVisibility,menu:(id,x,y,key)=>sceneTree.showTransitionMenu(id,x,y,key)});
const sceneTree=new SceneTreeRuntime({tree:$('sceneTree'),controls:[]},{queue:queueCommand,selectElement,selectTransition,
 openTokens:openSceneToken,
 pickLayer:layer=>{
  if(layer.floorId!==currentFloorID)setFloor(layer.floorId);
  mediaSelectLayer(layer.id);
 },
 setFloor,getFloor:()=>currentFloorID,focusElement,updateTransition,setWalkableTool,getWalkableTool:()=>walkableTool,setRenderBoundsTool,getRenderBoundsTool:()=>renderBoundsTool,openObjectEditor,objectActionMenuItems});
const areaEditor=new AreaEditor({getState:()=>state,getFloor:()=>currentFloorID,getCamera:()=>camera,queue:queueCommand,changed:()=>{dirty=true;refreshEditorHistory();},toast});
sceneTree.areaEditor=areaEditor;
sceneTree.onLayersRebuilt=()=>{
 if(bestiary?.explorer.layers)bestiary.updateLayerContext();
 mediaMarkLayer();
 if(bestiary?.explorer.layers||mediaLibrary.opened&&!mediaLibrary.picker)bestiary.explorer.characters.render();
};
let characterLayerFrame;
function scheduleCharacterLayers(){
 if(characterLayerFrame||!bestiary.explorer.layers&&(!mediaLibrary.opened||mediaLibrary.picker))return;
 characterLayerFrame=requestAnimationFrame(()=>{
  characterLayerFrame=null;
  if(bestiary.explorer.layers||mediaLibrary.opened&&!mediaLibrary.picker)bestiary.explorer.characters.render();
 });
}
let mediaLayerScene='';const mediaLayersByFloor=new Map();
function mediaSceneContext(floorId=currentFloorID){
 const sceneId=state?.scene?.id||'';
 if(mediaLayerScene!==sceneId){mediaLayersByFloor.clear();mediaLayerScene=sceneId;}
 // Dragging onto a specific layer is explicit. Automatic placement requires visibility.
 const visual=state?orderedLayers(state,floorId).filter(l=>l.kind==='visual'):[];
 const layers=visual.filter(l=>!l.locked);
 const visible=state?.floors?.[floorId]?.opacity>0?layers.filter(l=>l.visible&&l.opacity>0):[];
 const chosen=mediaLayersByFloor.get(floorId);
 const layerId=visible.find(l=>l.id===chosen)?.id||visible.at(-1)?.id||'';
 return {sceneId,floorId,layerId,layers,allLocked:visual.length>0&&!layers.length};
}
function mediaMarkLayer(){
 if(!isEditorView()||(!mediaLibrary.opened&&!bestiary?.explorer.layers)||mediaLibrary.picker)return;
 const {layerId}=mediaSceneContext();
 const {targetName,treeOptions}=mediaLibrary.ui;
 targetName.title=targetName.textContent=layerId?'На слой · '+state.layers[layerId].name:'Выберите доступный слой';
 treeOptions.hidden=!selectedElement;
 $('sceneTree').querySelectorAll('.tree-layer-row').forEach(row=>row.classList.toggle('media-selected-layer',!selectedElement&&row.dataset.layerId===layerId));
}
function mediaSelectLayer(layerID){
 const l=state?.layers?.[layerID];
 if(l?.kind!=='visual'||!isEditorView())return;
 mediaLayersByFloor.set(l.floorId,l.id);mediaMarkLayer();
}
async function mediaRequest(path,body,signal,blob=false){const url=new URL('/api/media-library'+path,location.origin);url.searchParams.set('session',credentials.session);const headers=campaignHeaders();if(body!==undefined&&!(body instanceof FormData))headers['Content-Type']='application/json';const res=await diagnosticFetch(url,{headers,method:body===undefined?'GET':'POST',body:body===undefined?undefined:body instanceof FormData?body:JSON.stringify(body),signal});if(!res.ok){const raw=await res.text();let msg=raw;try{msg=JSON.parse(raw).error||JSON.parse(raw).message||raw;}catch{}throw Object.assign(Error(msg),{status:res.status});}return blob?res.blob():res.json();}
const mediaLibrary=new CampaignMediaLibrary({mount:$('mediaLibraryMount'),workspace:$('workspace'),canvas:$('board'),toggle:$('mediaLibraryToggle'),request:mediaRequest,identity:()=>`${credentials?.session||''}/${state?.you?.id||''}`,allowed:isEditorView,toast,
 tree:sceneTree,context:mediaSceneContext,
 mapKey:key=>{
  if(!selectedElement)return false;
  if(key==='Delete'){deleteSelectedAssets();return true;}
  if(key==='d'&&copyAssets()){pasteAssets();return true;}
  if(key==='c'&&copyAssets()){mediaLibrary.clearClipboard();return true;}
  if(key==='v')return pasteAssets();
  return false;
 },
 openTree:pane=>{
  pane.prepend($('sceneTree'));sceneTree.section='layers';sceneUI.show('media');
  bestiary.restore();
  sceneTree.update(state,selectedElement,selectedTransition,true);mediaMarkLayer();bestiary.explorer.characters.render();
 },
 treeMenu:r=>sceneTree.showElementMenu(selectedElement,r.right,r.top),
 place:async(paths,event,layer)=>{
  if(!isEditorView())return;
  const ctx=mediaSceneContext(layer?.floorId),layerId=layer?.id||ctx.layerId;
  if(ctx.allLocked)throw Error('Все слои заблокированы');
  if(!layerId)throw Error('Для размещения нужен видимый незаблокированный слой изображений');
  if(!ctx.layers.some(l=>l.id===layerId))throw Error('Выбранный слой больше недоступен');
  const p=event?point(event):{x:viewport.w/2,y:viewport.h/2};
  if(actionTargetPicker.request||transitionDraft||walkableTool||renderBoundsTool)throw Error('Сначала завершите текущую операцию на карте');
  const result=await mediaRequest('/place',{paths,sceneId:ctx.sceneId,floorId:ctx.floorId,layerId,x:camera.x+p.x/camera.scale,y:camera.y+p.y/camera.scale});
  if(state?.scene.id===ctx.sceneId&&isEditorView()){
   if(ctx.floorId!==currentFloorID)setFloor(ctx.floorId);
   mediaSelectLayer(layerId);
   if(mediaLibrary.opened&&!mediaLibrary.picker&&result.lastElementId){
    mediaLibrary.pendingReveal={id:result.lastElementId,sceneId:ctx.sceneId,floorId:ctx.floorId};
    revealPlacedImage();
   }
  }
  return result;
 }
});
function revealPlacedImage(){
 const pending=mediaLibrary.pendingReveal;
 if(!pending)return;
 if(!mediaLibrary.opened||mediaLibrary.picker||!isEditorView()||pending.sceneId!==state.scene.id){mediaLibrary.pendingReveal=null;return;}
 if(pending.floorId!==currentFloorID||!state.elementCatalog?.[pending.id])return;
 mediaLibrary.pendingReveal=null;
 const area=mediaLibrary.keyArea;
 selectElement(pending.id);
 mediaLibrary.keyArea=area;
}
const transitionNameLabel=document.createElement('label'),transitionNameInput=document.createElement('input'),transitionShowName=document.createElement('button');transitionNameLabel.textContent='Название';transitionNameInput.id='transitionName';transitionNameInput.maxLength=120;transitionNameLabel.append(transitionNameInput);transitionShowName.id='transitionShowName';transitionShowName.type='button';transitionShowName.className='subtle wide';$('transitionProperties').querySelector('h2').after(transitionNameLabel,transitionShowName);let transitionNameTimer=null;
const sceneRenderIndex=new SceneRenderIndex();
const renderBoundsPaths=new FloorRenderBoundsPathCache();
const boundaryFeather=new RenderBoundaryFeather();
const renderBoundsResources=new FloorRenderBoundsResourceCache();
let camera = {x: 0, y: 0, scale: .75}, viewport = {w: 1, h: 1, pixelWidth: 1, pixelHeight: 1}, grid = null;
const REGION_PREFETCH=.5,MAX_REGION_SPAN=524288,INITIAL_SCENE_SCALE=.75,INITIAL_REGION_WORLD_SPAN=6144,VIEWPORT_SAVE_INTERVAL=10000;let regionInFlight=false,regionZoomScale=null,regionLastZoomAt=-Infinity,regionShrinkAt=Infinity,sceneCameraInitialized=false,viewportSaveTimer,viewportSaveDirty=false,viewportLastSave=0;
let openingViewport=null,workspaceSize=viewport,sceneResizePending=false;
let dirty = true, lastFrame = 0, lastMove = 0;
let geometryMode='walls',pendingGeometry=null,wallEditorScene='';
const areaTools={movement:'brush',render:'brush'};
const floorGrid=new GeometryFloorGrid((floorId,mode)=>{
 if(!isEditorView()||drag||obstacleEditor.pending||pendingGeometry||!state?.floors?.[floorId])return;
 if(floorId!==currentFloorID){
  // The board still belongs to the old floor until the view response arrives.
  if(setFloor(floorId))pendingGeometry={floorId,mode};
  return;
 }
 activateGeometry(mode);
});
function refreshGeometry(){
 if(sceneUI?.current!=='obstacles')return;
 if(pendingGeometry&&!state.floors[pendingGeometry.floorId])pendingGeometry=null;
 if(pendingGeometry?.floorId===currentFloorID){
  const {mode}=pendingGeometry;
  pendingGeometry=null;
  if(activateGeometry(mode))return;
 }
 floorGrid.update(orderedFloors(state).reverse(),currentFloorID,geometryMode);
}
function activateGeometry(mode){
 if(sceneUI.current!=='obstacles'||!isEditorView()||drag||mapTools.gesture||actionTargetPicker.request)return false;
 // Keep one server pause across tools and floors until the entire panel closes.
 if(!wallEditorScene){
  if(!state.wallEditorSession||socket?.readyState!==WebSocket.OPEN)return false;
  if(!queueCommand('npcBehavior',{sceneId:state.scene.id,npcEdit:{operation:'wallEditor',value:true,editorSession:state.wallEditorSession},previewRevision:state.previewRevision||0}))return false;
  wallEditorScene=state.scene.id;
 }
 if(mode==='walls'&&!obstacleEditor.open())return false;
 geometryMode=mode;
 $('sceneDock').dataset.geometry=mode;
 $('sidebarMap').hidden=mode==='walls';
 if(mode!=='walls'){
  $('sidebarMap').prepend($('sceneTree'));
  sceneTree.section='boundaries';
  sceneTree.boundaryKind=mode;
  setAreaTool(mode,areaTools[mode]);
 }else if(!obstacleEditor.mode.value)obstacleEditor.chooseTool('select');
 $('sidebar').scrollTop=0;
 floorGrid.update(orderedFloors(state).reverse(),currentFloorID,mode);
 return true;
}
const sidebarSections={actors:{button:$('objectsTab'),panel:$('sidebarObjects')},members:{button:$('campaignMembers'),panel:$('sidebarMembers')},obstacles:{button:$('obstaclesTab'),panel:$('sidebarObstacles')}};
function showSidebarSection(name,wallId=''){
 if(!state||(!isEditorView()&&name!=='actors'&&name!=='members'))return;
 for(const [key,{panel}] of Object.entries(sidebarSections))panel.hidden=key!==name;
 sceneUI.show(name);
 if(name==='obstacles'){
  // Select before opening so a saved drawing tool won't resume its draft.
  if(wallId&&obstacleEditor.mode.value!=='select')obstacleEditor.chooseTool('select');
  if(!activateGeometry(wallId?'walls':geometryMode))sceneUI.close();
  else{
   mapTools.restorePointer();
   if(wallId)obstacleEditor.selectEdge(wallId,false);
  }
 }
}
for(const [name,section] of Object.entries(sidebarSections))section.button.onclick=()=>showSidebarSection(name);
const inspector=document.querySelector('.inspector'),inspectorFrame=document.createElement('div');
inspectorFrame.className='inspector-frame';
inspector.before(inspectorFrame);inspectorFrame.append(inspector);
const emptySheet=document.createElement('p');
emptySheet.className='empty-sheet muted';
emptySheet.textContent='Здесь откроется чарлист последнего выбранного персонажа';
inspectorFrame.append(emptySheet);
// A catalogue can temporarily cover the inspector without changing its watched
// character. Detached character sheets use that same subscription, not a token.
const bestiaryMount=document.createElement('section');bestiaryMount.id='bestiaryMount';inspectorFrame.append(bestiaryMount);
const bestiaryToggle=$('bestiaryToggle');
const floatHandle=document.createElement('header');floatHandle.className='bestiary-float-handle';floatHandle.hidden=true;const floatTitle=document.createElement('span');floatTitle.textContent='Чарлист';const floatDock=document.createElement('button');floatDock.type='button';floatDock.className='subtle';floatDock.innerHTML=bestiaryIcon('book');floatDock.title='Закрепить в боковой панели';floatDock.setAttribute('aria-label',floatDock.title);floatDock.onclick=()=>showBestiarySheet(false);const floatClose=document.createElement('button');floatClose.type='button';floatClose.className='subtle';floatClose.innerHTML=bestiaryIcon('close');floatClose.setAttribute('aria-label','Закрыть чарлист');floatClose.title='Вернуться к персонажам';floatClose.onclick=()=>openBestiary();floatHandle.append(floatTitle,floatDock,floatClose);inspector.prepend(floatHandle);
let floatingSheet=false,floatDrag=null,lastBestiarySheet=null;
// Remember only the identity, not a second snapshot or subscription.
function rememberBestiarySheet(snapshot,template){
 if(!state||!snapshot?.characterId)return;
 const id=template?presetSheetState.id:snapshot.characterId,token=navigationToken(selected);
 lastBestiarySheet={session:credentials.session,scene:objectContext(),id,preset:template,
  tokenId:token?.characterInstanceId===id?token.id:''};
}
function currentSheetTarget(){
 const recent=lastBestiarySheet;
 return recent&&recent.session===credentials?.session&&recent.scene===objectContext()?recent:null;
}
function returnToBestiarySheet(){
 if(!state||previewSwitchPending||pendingActiveSwitch||!confirmLeaveEdit(returnToBestiarySheet))return;
 const recent=currentSheetTarget(),gm=isEditorView(),valid=token=>sheetAvailable(token,gm,state.you.id,state.playerPreview,state.activeTokenId);
 const tokens=gm?state.tokenCatalog||state.tokens:state.ownedTokens;
 const remembered=navigationToken(recent?.tokenId);
 const token=valid(remembered)&&remembered.characterInstanceId===recent?.id?remembered:
  recent&&!recent.preset?Object.values(tokens||{}).find(t=>t.characterInstanceId===recent.id&&valid(t)):null;
 if(token){focusListedToken(token.id);return;}
 if(recent&&gm){openBestiaryEntry(recent);return;}
 const active=navigationToken(selected||state.activeTokenId);
 if(valid(active)){focusListedToken(active.id);return;}
 showBestiarySheet(false);
}
function sheetIsOpen(){const snapshot=sheetSnapshot();return !!snapshot&&snapshot.characterId===(presetSheetState?.data.sheet.characterId||directSheetID||navigationToken(selected)?.characterInstanceId)&&!characterPanel.hidden;}
function syncBestiarySheet(){
 $('sceneDock').classList.toggle('sheet-empty',!presetSheetState&&!directSheetID&&
  !sheetAvailable(navigationToken(selected),isEditorView(),state?.you?.id,state?.playerPreview,state?.activeTokenId));
 if(floatingSheet&&!sheetIsOpen()&&!directSheetID&&!presetSheetState&&!selected)setSheetFloating(false);
}
function setSheetFloating(value){
 if(floatingSheet===!!value)return;
 floatingSheet=!!value;
 inspectorFrame.classList.toggle('bestiary-floating',floatingSheet);
 floatHandle.hidden=!floatingSheet;
 $('characterFloatToggle').hidden=floatingSheet||!isEditorView()||!sheetIsOpen();
 if(floatingSheet){
  floatDock.before(characterTopbar);
  floatTitle.textContent=sheetSnapshot()?.instance?.name||'Чарлист';
  inspectorFrame.classList.add('mobile-open');
 }else{
  dockNavigation.append(characterTopbar);
  for(const prop of ['left','top','width','height'])inspector.style.removeProperty(prop);
 }
}
floatHandle.onpointerdown=e=>{if(e.button!==0||e.target.closest('button'))return;const r=inspector.getBoundingClientRect();floatDrag={id:e.pointerId,x:e.clientX-r.left,y:e.clientY-r.top};floatHandle.setPointerCapture(e.pointerId);e.preventDefault();};
floatHandle.onpointermove=e=>{if(floatDrag?.id!==e.pointerId)return;const w=inspector.offsetWidth,h=inspector.offsetHeight;inspector.style.left=`${Math.max(0,Math.min(innerWidth-w,e.clientX-floatDrag.x))}px`;inspector.style.top=`${Math.max(0,Math.min(innerHeight-h,e.clientY-floatDrag.y))}px`;};
floatHandle.onlostpointercapture=()=>{floatDrag=null;};
function showBestiary(floating=false,tokenFloor){if(!isEditorView())return;if(transitionsOpen)setTransitionsOpen(false);closeObjectPresets();if(!mediaLibrary.picker)mediaLibrary.closePanel();inspectorFrame.classList.add('bestiary-open','mobile-open');bestiaryToggle.classList.add('active');bestiaryToggle.setAttribute('aria-pressed','true');setSheetFloating(floating);sceneUI.show('bestiary');bestiary.open(tokenFloor);syncBestiarySheet();}
function openBestiary(tokenFloor){if(!isEditorView()||!confirmLeaveEdit(()=>openBestiary(tokenFloor)))return;showBestiary(false,tokenFloor);}
function closeBestiary(){bestiary?.close();inspectorFrame.classList.remove('bestiary-open');bestiaryToggle.classList.remove('active');bestiaryToggle.setAttribute('aria-pressed','false');setSheetFloating(false);}
function showBestiarySheet(floating){
 if(transitionsOpen)setTransitionsOpen(false);closeObjectPresets();
 if(floating)showBestiary(true);else{closeBestiary();sceneUI.show('sheet');}
 inspectorFrame.classList.add('mobile-open');
 if(sheetIsOpen())rememberBestiarySheet(sheetSnapshot(),!!presetSheetState);
 syncBestiarySheet();
}
function openBestiaryEntry(entry,floating=false,context=null){if(!isEditorView()||!entry||transitionDraft||!confirmLeaveEdit(()=>openBestiaryEntry(entry,floating,context)))return;bestiary.sheetContext=context;if(entry.preset){void openPresetSheet(entry.id,true,floating);return;}
 const token=navigationToken(entry.tokenId);if(token?.characterInstanceId===entry.id){select(token.id,true);showBestiarySheet(floating);return;}
 // The saved character may have no token anywhere. Watch its existing ID.
 select(null,true);directSheetID=entry.id;selectedAssets.clear();selectedElement=null;selectedTransition='';closeTokenCreatePanel();syncCharacterWatch();fillProperties();fillElementProperties();fillTransitionProperties();showBestiarySheet(floating);}
function placeBestiaryEntries(placements,event){
 if(!isEditorView()||!placements.length)return;
 if(!currentFloorID||actionTargetPicker.request||transitionDraft||walkableTool||renderBoundsTool)return toast('Сначала завершите текущую операцию на карте');
 const p=event?point(event):{x:viewport.w/2,y:viewport.h/2},center={x:camera.x+p.x/camera.scale,y:camera.y+p.y/camera.scale};
 const count=placements.reduce((n,op)=>n+op.count,0),npcSpawn={placements,count,center};
 if(count>512||new TextEncoder().encode(JSON.stringify(npcSpawn)).length>maxGestureBytes-1024)return toast('Слишком много персонажей для одной операции');
 queueCommand('npcSpawn',{sceneId:state.scene.id,floorId:currentFloorID,previewRevision:state.previewRevision||0,token:{color:defaultTokenColor},npcSpawn});
}
function centerBestiaryEntry(entry){if(isEditorView())centerMapToken(navigationToken(entry.tokenId));}
function centerMapToken(token){
 if(!token)return;
 pauseRpgCamera();
 camera.x=token.x-viewport.w/(2*camera.scale);
 camera.y=token.y-viewport.h/(2*camera.scale);
 scheduleViewportSave();
 if(token.floorId!==currentFloorID)setFloor(token.floorId,true);
 else ensureSceneRegion(currentViewRegion());
 dirty=true;
}
function focusCombatActor({tokenId},center=true){
 if(!state||pendingActiveSwitch||previewSwitchPending)return;
 const gm=isEditorView(),token=navigationToken(tokenId);
 const target=combatFocusTarget(state,tokenId,token,gm,currentFloorID);
 if(!target)return toast('Положение участника недоступно');
 const {position,activate,openSheet}=target;
 if(activate){activatePlayerToken(token,center);return;}
 if(!gm&&!openSheet&&(hiddenByVision(position.x,position.y)||!pointInRenderBounds(state,position.floorId,position.x,position.y)))return toast('Участник вне поля зрения');
 if(openSheet){
  if(!confirmLeaveEdit(()=>focusCombatActor({tokenId},center)))return;
  select(tokenId);
  if(selected!==tokenId)return;
 }
 if(center||!openSheet)centerMapToken(position);
}
function addBestiaryCharacter(tab){if(!isEditorView())return;if(tab==='presets'){const input=document.createElement('input');input.type='file';input.accept='.toml';input.multiple=true;const context=credentials.session;input.onchange=async()=>{const files=[...input.files];if(!files.length)return;try{if(files.some(f=>!f.name.toLowerCase().endsWith('.toml'))||files.reduce((n,f)=>n+f.size,0)>1048576)throw Error('Выберите TOML-файлы общим размером до 1 МиБ');const zip=await libraryFilesZip(files);if(!isEditorView()||credentials.session!==context)return;await settingsCenter.open('rules');if(isEditorView()&&credentials.session===context&&!definitionsEditor.backdrop.hidden)definitionsEditor.browser.openImport(zip,new Set(files.map(f=>f.name)));}catch(e){toast(e.message);}};input.click();return;}
}
bestiary=new Bestiary(bestiaryMount,{allowed:isEditorView,identity:()=>`${credentials?.session||''}/${state?.you?.id||''}`,context:objectContext,ownerName:id=>state?.members?.[id]?.name||id,openEntry:openBestiaryEntry,center:centerBestiaryEntry,add:addBestiaryCharacter,toast,
 canvas,queue:queueCommand,close:()=>$('sidebarToggle').click(),floating:()=>floatingSheet,floor:()=>currentFloorID,floors:()=>state?.floors||{},
 location:()=>({sceneId:objectContext(),floorId:currentFloorID,previewRevision:state?.previewRevision||0}),
 send:cmd=>sendEdit({...cmd,sceneId:objectContext(),previewRevision:state?.previewRevision||0},send),
 point:npcMapPoint,scale:()=>camera.scale,color:()=>defaultTokenColor,diameter:()=>settingsOf(state).defaultTokenSize,
 repaint:()=>{dirty=true;},canPaint:canPlaceObjectPreset,setFloor,
 imageLayers:floor=>sceneUI.role==='build'?orderedLayers(state,floor).reverse().filter(l=>l.kind==='visual'):[],
 layerTree:()=>sceneUI.role==='build'?sceneTree:null,
 tokens:()=>state?.tokenCatalog||state?.tokens||{},layersChanged:scheduleCharacterLayers,
 attachLayers:pane=>{
  const tree=$('sceneTree');
  if(tree.parentElement===pane)return;
  pane.prepend(tree);sceneTree.section='layers';
  sceneTree.update(state,selectedElement,selectedTransition,true);mediaMarkLayer();
 },
 detachLayers:tree=>$('sidebarMap').prepend(tree),
 images:(floor,id)=>{
  const layer=state?.layers?.[id];
  if(layer?.kind!=='visual'||layer.floorId!==floor||sceneUI.role!=='build')return;
  setFloor(floor);closeBestiary();mediaLibrary.open();mediaSelectLayer(id);
  mediaLibrary.ui.split.visible(true);
 },
 owners:()=>Object.values(state?.members||{}).filter(m=>!isGM(m)&&!m.revoked),
 assignPlacedOwner:(placement,ownerIds,characterId)=>isEditorView()&&queueCommand('properties',{characterId,token:{id:placement.tokenId},properties:{ownerIds}},placement.sceneId),
 health:e=>{const r=state?.characterDisplays?.[e.id]?.resources?.hp;return r?r.current.value+' / '+r.initial.value+' ЗД':'';},
 highlight:e=>{const id=e?.tokenId?e.id:'';if(bestiary.highlight!==id){bestiary.highlight=id;dirty=true;}},
 markSelection:(ids,tokens)=>{bestiary.marked=ids;bestiary.markedTokens=tokens;dirty=true;},
 mapGesture:()=>!!mapFrame||drag?.type==='tokenGroup'||drag?.type==='token',
 remove:entries=>{
  if(!isEditorView()||stopped||!outbox)return;
  if(entries.length>512)return toast('Выберите до 512 токенов за один раз');
  const commands=[];
  for(const e of entries){
   if(navigationToken(e.tokenId)?.characterInstanceId!==e.id)continue;
   commands.push({type:'delete',sceneId:state.scene.id,token:{id:e.tokenId}});
  }
  if(!queueTokenBatch(outbox,commands))return;
  if(commands.some(c=>c.token.id===selected))select(null,true);
 },
 place:placeBestiaryEntries,
 organize:body=>presetAPI('/api/bestiary/folders',body),
 load:async (signal,options)=>{const query=new URLSearchParams({session:credentials.session,kind:'bestiary',scene:objectContext(),...options});const response=await diagnosticFetch(`/api/characters?${query}`,{headers:campaignHeaders(),signal,cache:'no-store'});if(!response.ok)throw Error(await response.text());return response.json();},thumb:loadDefinitionAvatar,artwork:(id,signal)=>fetchObjectImagePart({asset:{id},sheet:true},'artwork.png',signal)});
const objectPresetsMount=document.createElement('section');objectPresetsMount.id='objectPresetsMount';inspectorFrame.append(objectPresetsMount);
const objectPresetsToggle=$('objectPresetsToggle');
const objectPresetIdentity=()=>`${credentials?.session||''}/${state?.you?.id||''}`;
function objectPresetURL(path,id){const q=new URLSearchParams({session:credentials.session});if(id)q.set('id',id);return `/api/scene/${path}?${q}`;}
async function readObjectPresetAPI(path,id,signal){const res=await diagnosticFetch(objectPresetURL(path,id),{headers:campaignHeaders(),signal,cache:'no-store'});if(!res.ok)throw Error(await res.text());return res.json();}
const objectPresetEditor=new SceneObjectEditor({preset:true,read:(_ctx,id)=>readObjectPresetAPI('object-preset',id),pick:options=>mediaLibrary.openPicker(options),fetchPart:fetchObjectImagePart,context:objectPresetIdentity,toast,optimistic:()=>{},save:async(_ctx,id,properties)=>{const saved=await api(objectPresetURL('object-preset',id),properties);return saved;}});
let presetDropPointer=null,presetDropLayer=null;
function canPlaceObjectPreset(){return isEditorView()&&currentFloorID&&!actionTargetPicker.request&&!transitionDraft&&!walkableTool&&!renderBoundsTool&&!previewSwitchPending;}
function markPresetDropLayer(id){
 if(presetDropLayer?.dataset.layerId===id&&presetDropLayer.isConnected)return;
 presetDropLayer?.classList.remove('preset-drop-layer');presetDropLayer=null;
 if(id){presetDropLayer=[...$('sceneTree').querySelectorAll('.tree-layer-row')].find(row=>row.dataset.layerId===id)||null;presetDropLayer?.classList.add('preset-drop-layer');}
}
function clearPresetDrop(){markPresetDropLayer(null);if(presetDropPointer){presetDropPointer=null;dirty=true;}}
function resolvePresetTarget(p,load=false){
 if(!canPlaceObjectPreset()||!p||p.floorId!==currentFloorID||p.sceneId!==objectContext())return {target:null,loading:false};
 const x=camera.x+p.x/camera.scale,y=camera.y+p.y/camera.scale;
 const budget={remaining:2,deferred:false};
 const result=objectAssignmentTarget(state,currentFloorID,x,y,sceneRenderIndex,e=>assignmentMasks.coverageAt(e,state.assets?.[e.assetId],x,y,load?requestImage:null,budget),state.objectGlow?.occlusionThreshold??85,p.preferTop);
 if(budget.deferred)dirty=true;
 return result;
}
function presetPointer(event){return {...point(event),floorId:currentFloorID,sceneId:objectContext(),preferTop:event.shiftKey};}
function assignObjectPreset(entry,event){
 if(!canPlaceObjectPreset())return toast('Сначала завершите текущую операцию на карте');
 const {target,loading}=resolvePresetTarget(presetPointer(event));
 if(!target)return toast(loading?'Подождите загрузки прозрачности изображения':'Нет доступного ассета без интерактивности под курсором');
 if(!queueCommand('elementUpdate',{sceneObjectPresetId:entry.id,element:{id:target.id},elementProperties:{}}))toast('Дождитесь подключения к серверу');
}
async function placeObjectPreset(entry,event,mode='place'){
 if(!canPlaceObjectPreset())return toast('Сначала завершите текущую операцию на карте');
 const context=mediaSceneContext(),identity=objectPresetIdentity(),p=event?point(event):{x:viewport.w/2,y:viewport.h/2},x=camera.x+p.x/camera.scale,y=camera.y+p.y/camera.scale;
 const layer=objectPlacementLayer(state,context.floorId,context.layerId);
 if(!layer)return toast('Нужен видимый визуальный слой');
 try{const asset=mode!=='marker'&&entry.assetId?await api(objectPresetURL('object-preset/prepare',entry.id),{}):null;
 if(!isEditorView()||identity!==objectPresetIdentity()||context.sceneId!==objectContext()||context.floorId!==currentFloorID)return;
 if(!canPlaceObjectPreset())return toast('Сначала завершите текущую операцию на карте');
 const destination=objectPlacementLayer(state,context.floorId,layer.id);
 if(!destination)return toast('Нужен видимый визуальный слой');
 const size=Math.max(24,Math.min(256,gridSpec(settingsOf(state)).step||48)),width=asset?.width||size,height=asset?.height||size;
 if(!queueCommand('elementCreate',{sceneObjectPresetId:entry.id,sceneObjectWithoutAsset:!asset,element:{assetId:asset?.id||'',floorId:context.floorId,layerId:destination.id,visible:true,opacity:1,transform:{x:x-width/2,y:y-height/2,width,height,rotation:0}}}))toast('Дождитесь подключения к серверу');
 }catch(error){toast(error.message);}
}
// Highlight the actual assignment candidate above the scene, without changing ordinary hover.
function drawPresetDropTarget(){
 if(!presetDropPointer||!objectPresets.opened||!objectPresets.dragId)return;
 const {target}=resolvePresetTarget(presetDropPointer,true);
 if(!target)return;
 const t=target.transform,m=assignmentMasks.get(state.assets?.[target.assetId]);if(!m)return;
 const sx=t.width/m.w,sy=t.height/m.h,scale=Math.sqrt(sx*sy)*camera.scale,path=assignmentMasks.outline(m);
 ctx.save();ctx.globalAlpha=1;ctx.translate(t.x+t.width/2,t.y+t.height/2);ctx.rotate(t.rotation*Math.PI/180);ctx.translate(-t.width/2,-t.height/2);ctx.scale(sx,sy);ctx.lineJoin='round';ctx.lineCap='round';
 ctx.strokeStyle=paint.bg+'b8';ctx.lineWidth=9/scale;ctx.stroke(path);ctx.strokeStyle=paint.ok;ctx.lineWidth=4/scale;ctx.stroke(path);ctx.strokeStyle=paint.text;ctx.lineWidth=1.5/scale;ctx.stroke(path);ctx.restore();
}
const objectPresets=new ObjectPresetCatalog(objectPresetsMount,{identity:objectPresetIdentity,load:signal=>readObjectPresetAPI('object-presets',null,signal),thumb:(id,signal)=>fetchObjectImagePart({asset:{id},editor:true},'media-thumb.png',signal),edit:id=>objectPresetEditor.open(id,id===''),menu:(entry,e)=>sceneTree.menu([['Редактировать пресет',()=>objectPresetEditor.open(entry.id)],['Разместить на карте',()=>placeObjectPreset(entry)],['Разместить маркер',()=>placeObjectPreset(entry,null,'marker')]],e.clientX,e.clientY)});
function closeObjectPresets(){clearPresetDrop();objectPresets.close();inspectorFrame.classList.remove('object-presets-open');objectPresetsToggle.classList.remove('active');objectPresetsToggle.setAttribute('aria-pressed','false');}
function openObjectPresets(){if(!isEditorView()||!confirmLeaveEdit(openObjectPresets))return;if(transitionsOpen)setTransitionsOpen(false);closeBestiary();if(!mediaLibrary.picker)mediaLibrary.closePanel();inspectorFrame.classList.add('object-presets-open','mobile-open');objectPresetsToggle.classList.add('active');objectPresetsToggle.setAttribute('aria-pressed','true');sceneUI.show('presets');objectPresets.open();}
objectPresetsToggle.onclick=()=>objectPresets.opened?closeObjectPresets():openObjectPresets();
$('mediaLibraryToggle').addEventListener('click',closeObjectPresets,true);
canvas.addEventListener('dragover',e=>{if(objectPresets.opened&&objectPresets.dragId&&e.dataTransfer.types.includes(OBJECT_PRESET_DRAG)){e.preventDefault();e.dataTransfer.dropEffect='copy';if(objectPresets.dragMode==='attach'){presetDropPointer=presetPointer(e);dirty=true;}else if(canPlaceObjectPreset()){const c=mediaSceneContext();markPresetDropLayer(objectPlacementLayer(state,c.floorId,c.layerId)?.id);}else markPresetDropLayer(null);}});
canvas.addEventListener('dragleave',clearPresetDrop);document.addEventListener('dragend',clearPresetDrop);
canvas.addEventListener('drop',e=>{const mode=objectPresets.dragMode,entry=objectPresets.readDrop(e);if(!entry)return;e.preventDefault();clearPresetDrop();if(mode==='attach')assignObjectPreset(entry,e);else void placeObjectPreset(entry,e,mode);});
bestiaryToggle.onclick=()=>bestiary.opened?closeBestiary():openBestiary();$('mediaLibraryToggle').addEventListener('click',closeBestiary,true);


let bytesIn = 0, bytesOut = 0, tileBytes = 0, stopped = false, toastTimer, retry = 0;
let wanted = new Set(), activeLoads = 0, cacheHits = 0;
const confirmedCombatMoves=new Map();
const visionMemory=new VisionMemory(),fogOfWar=new FogOfWar();
const maneuverSight=new ManeuverSight(null,count=>toast(count===1?'Замечен персонаж':'Краткое обнаружение · '+count));
const npcPlayback=new NPCPlayback();
const isPlayerToken=token=>token.ownerIds?.some(owner=>state.members[owner]&&!isGM(state.members[owner])&&!state.members[owner].revoked);
const eligibleNPC=token=>token.characterInstanceId&&!isPlayerToken(token);
const npcManager=new NPCManagement({
 avatar:loadDefinitionAvatar,
 color:defaultTokenColor,transmit:send,
 center:id=>centerBestiaryEntry({tokenId:id}),
 resources:()=>({images:memoryBytes+artwork.bytes,disk:diskEnabled?diskBytes:null,diskReads,diskWrites,tileBytes,playing:npcPlayback.activeCount}),
 stage:$('stage'),getState:()=>state,floor:()=>currentFloorID,camera:()=>camera,allowed:isEditorView,
 pose:t=>npcPlayback.plans.get(t.id)?.pose||displayedToken(t),eligible:eligibleNPC,queue:queueCommand,toast,changed:()=>{dirty=true;},
 prepare:()=>{
  if(drag||actionTargetPicker.request||mapTools.gesture||!isEditorView())return false;
  if(transitionDraft)cancelTransitionDraft();
  if(walkableTool)setWalkableTool('');
  if(renderBoundsTool)setRenderBoundsTool('');
  setAssetAreaTool(false);obstacleEditor.deactivate();mapTools.deactivate();canvas.focus();return true;
 }
});
function npcMapPoint(event){
 const p=point(event);return {x:camera.x+p.x/camera.scale,y:camera.y+p.y/camera.scale};
}
function acceptNPCPlans(patch,received,reset=false){
 if(patch&&patch.floorId!==state.currentFloorId)return;
 const cancelled=npcPlayback.apply(patch,received,performance.now(),reset);
 if(!cancelled){dirty=true;send({type:'sync'});return;}
 for(const t of cancelled){
  const current=state.tokens[t.id];
  if(!current||current.floorId!==t.floorId||current.transitionRevision!==t.transitionRevision)continue;
  const token={...current,x:t.x,y:t.y,lookAngle:t.lookAngle};
  state.tokens[t.id]=token;tokenIndex.set(token);
  // A stop can arrive between two paints. Let the usual distance, wall
  // and movement checks reconcile the last drawn pose with the stop.
  if(visuals.has(t.id))movingTokens.add(t.id);
 }
 if(patch||reset)dirty=true;
}
function sightContext(){return predictionContext()+visionPresentationContext(state?.vision);}
function acceptManeuverSight(msg,priorVision){
 const report=msg.sight,memory=msg.memory;
 const id=report?.mover||msg.combatMoveToken||memory?.mover;
 const realtime=report?.realtime||memory?.realtime;
 const move=confirmedCombatMoves.get(id),now=performance.now();
 const track=realtime?visuals.get(id)?.remotePositions:null;
 const stamp=msg.motions?.[id]||msg.motion;
 const end=track?.samples.at(-1),start=track?.samples.at(-2);
 const clock=realtime&&start&&end?.time>start.time&&end.stream===stamp?.stream&&end.index===stamp?.index?
  frameTime=>frameTime-now>800?1:Math.max(0,Math.min(1,(track.cursor-start.time)/(end.time-start.time))):null;
 const playback=move?memoryProgress(move,()=>performance.now(),()=>confirmedCombatMoves.get(id)===move):
  clock?()=>clock(performance.now()):null;
 if(!report){
  const a=maneuverSight.active;
  if(a&&(msg.combatMoveToken||msg.type==='delete'&&(msg.id===a.report.mover||a.managed.has(msg.id))||
   msg.type==='move'&&msg.id===a.report.mover||msg.removedTokens?.some(id=>a.managed.has(id))))maneuverSight.cancel();
  visionMemory.accept(memory,playback);
  if(memory)dirty=true;
  return;
 }
 if(report.autonomous&&msg.revision>maneuverSight.revision&&msg.sceneId===state.scene.id&&report.floorId===currentFloorID){
  const exits=new Set(report.events?.filter(e=>e.end<1&&!state.tokens[e.target]).map(e=>e.target));
  let missed=0;
  for(const target of exits)if(!npcPlayback.drawn.delete(target))missed++;
  if(missed&&visionVisual.memoryDisabled)toast(missed===1?'Замечен персонаж':'Краткое обнаружение · '+missed);
 }
 const duration=report.autonomous?0:realtime?Math.max(1,Math.min(350,report.stepMs||stamp?.first||60)):visionVisual.combatMoveMs;
 const before=priorVision?.predictionEyes?.find(e=>e.id===id);
 const after=state.vision?.predictionEyes?.find(e=>e.id===id);
 const eyeMove=!realtime&&before&&after&&!move?
  startConfirmedCombatMove({...before.center,lookAngle:before.heading},{...after.center,lookAngle:after.heading},now,duration):null;
 if(maneuverSight.accept(msg,{sceneId:state.scene.id,floorId:currentFloorID,context:sightContext(),tokens:state.tokens,
    moves:confirmedCombatMoves,now,duration,eyeMove,clock,memoryEnabled:report.autonomous||!visionVisual.memoryDisabled,
    live:id=>!!state.ownedTokens?.[id]||id===state.activeTokenId})){
  const a=maneuverSight.active;
  for(const id of a?.managed||[])entityReveals.remove('tokens',id);
  visionMemory.accept(memory,a?()=>maneuverSight.active===a?(a.clock?a.clock(performance.now()):a.at??0):1:playback);
  dirty=true;
 }
}
const visuals = new Map(), memory = new Map(), failures = new Map(), pending = new Map();
const MIB=1024*1024,DISK_LIMIT=512*MIB,DISK_LOW_WATER=Math.floor(DISK_LIMIT*9/10),IMAGE_MEMORY_SETTING_KEY='atlas-image-memory-budget-v1',IMAGE_MEMORY_SETTINGS=new Set(['auto','64','128','256','512']);
const DISK_WRITE_QUEUE_LIMIT=32*1024*1024,DISK_WRITE_QUEUE_COUNT=64;
const ARTWORK_LIMIT=8*MIB;const tokenIndex=new SpatialIndex(),movingTokens=new Set(),artwork=new ArtworkCache(ARTWORK_LIMIT);
let appearanceRequest;
function syncAppearanceCatalog(revision){
 if(!revision||!credentials?.session)return;
 const request=loadAppearance(revision,credentials.session,campaignHeaders());
 if(request===appearanceRequest)return;
 appearanceRequest=request;
 request.then(()=>{if(appearanceRequest===request){artwork.clear();dirty=true;}}).catch(error=>{if(appearanceRequest===request)toast(error.message);});
}
const tokenEmotes=new TokenEmotes();
let emoteAudio,emoteScore,emoteSound=false,emoteSource,emoteBuffer,emoteSoundPending=false;
function stopEmoteSound(){
 if(!emoteSource)return;
 emoteSource.stop();emoteSource.disconnect();emoteSource=null;
}
async function toggleEmoteSound(){
 if(emoteSoundPending)return;
 if(emoteSound){emoteSound=false;stopEmoteSound();emoteBuffer=null;return;}
 emoteSoundPending=true;
 try{
  const Audio=window.AudioContext||window.webkitAudioContext;
  emoteAudio??=new Audio();
  const [module]=await Promise.all([import('./tokens/emote-audio.js'),emoteAudio.resume()]);
  emoteScore=module.reactionScore;emoteSound=true;
 }catch{toast('Не удалось включить звук эмоутов');}
 finally{emoteSoundPending=false;}
}
function playEmoteSound(id){
 if(!emoteSound||document.hidden||emoteAudio.state!=='running')return;
 stopEmoteSound();
 if(emoteBuffer?.id!==id)emoteBuffer={id,audio:emoteScore(emoteAudio,id-1)};
 const source=emoteAudio.createBufferSource();
 source.buffer=emoteBuffer.audio;source.connect(emoteAudio.destination);emoteSource=source;
 source.onended=()=>{source.disconnect();if(emoteSource===source)emoteSource=null;};
 source.start();
}
function emoteToken(){
 const id=isEditorView()?selected:state?.activeTokenId;
 const token=state?.tokens?.[id];
 return !pendingActiveSwitch&&token&&token.floorId===currentFloorID&&canMove(token)?token:null;
}
function sendEmote(id){
 const token=emoteToken();
 if(!token||!send({type:'mapEvent',sceneId:state.scene.id,floorId:token.floorId,previewRevision:state.previewRevision||0,
  mapEvent:{kind:'emote',id:token.id,emote:id}}))return false;
 return startEmote(token,id);
}
function startEmote(token,id){
 if(!token||token.floorId!==currentFloorID||!tokenEmotes.start(token,id,performance.now()))return false;
 dirty=true;
 playEmoteSound(id);
 return true;
}
function handleEmote(msg){
 if(msg.type!=='mapEvent'||msg.event?.kind!=='emote')return false;
 if(msg.sceneId!==state?.scene?.id||msg.floorId!==currentFloorID)return true;
 startEmote(state.tokens[msg.event.id],msg.event.emote);
 return true;
}
function readImageMemorySetting(){try{const value=localStorage.getItem(IMAGE_MEMORY_SETTING_KEY)||'auto';return IMAGE_MEMORY_SETTINGS.has(value)?value:'auto';}catch{return 'auto';}}
let imageMemorySetting=readImageMemorySetting(),memoryLimit=resolveImageMemoryBudgetMiB(navigator.deviceMemory,imageMemorySetting)*MIB,assetLimit=memoryLimit-ARTWORK_LIMIT;
const METADATA_CACHE_LIMIT=4096,tokenRows=new Map(),tokenRowAvatars=new Map(),diskTouches=new MetadataTouchTracker(METADATA_CACHE_LIMIT);
let memoryBytes = 0, diskBytes = 0, diskEnabled = true, cacheQueue = Promise.resolve();
let diskReads=0,diskWrites=0,diskEvictions=0,diskDrops=0,decodeCount=0,decodeMs=0;
const diskWriteBudget=new CacheWriteBudget(DISK_WRITE_QUEUE_COUNT,DISK_WRITE_QUEUE_LIMIT);
const dbPromise = new Promise(resolve => {
  if (!globalThis.indexedDB) { diskEnabled = false; resolve(null); return; }
  const req = indexedDB.open('atlas-assets-v1', 1);
  req.onupgradeneeded = () => req.result.createObjectStore('assets', {keyPath:'key'}).createIndex('used', 'used');
  req.onsuccess = () => resolve(req.result);
  req.onerror = () => { diag('warn','cache.open_failed',failureMetadata(req.error));diskEnabled = false; resolve(null); };
});
async function measureDisk(){
  const db=await dbPromise;if(!db)return;
  await new Promise(resolve=>{const tx=db.transaction('assets'),req=tx.objectStore('assets').openCursor();let total=0;
    req.onsuccess=()=>{const cursor=req.result;if(cursor){total+=cursor.value.size||cursor.value.blob?.size||0;cursor.continue();}else diskBytes=total;};
    tx.oncomplete=tx.onerror=tx.onabort=()=>resolve();
  });
}
const diskReady=measureDisk();
async function diskGet(key) {
  const db = await dbPromise; if (!db || !diskEnabled) return null;
  await diskReady;diskReads++;
  const now=Date.now(),touch=diskTouches.due(key,now);
  return new Promise(resolve => { const tx = db.transaction('assets',touch?'readwrite':'readonly'), store = tx.objectStore('assets'), req = store.get(key);
    let blob = null,touched=false;
    req.onsuccess = () => { if(req.result){blob=req.result.blob;if(touch){store.put({...req.result,used:now});touched=true;}} };
    tx.oncomplete = () => {if(touched)diskTouches.record(key,now);resolve(blob);}; tx.onerror = tx.onabort = () => {diag('warn','cache.read_failed',failureMetadata(tx.error));resolve(null);};
  });
}
function diskPut(key, blob) {
  const release=diskWriteBudget.acquire(blob.size);if(!release){diskDrops++;return;}
  cacheQueue = cacheQueue.then(async () => {
    const db = await dbPromise; if (!db || !diskEnabled) return;await diskReady;
    await new Promise(resolve => {const tx = db.transaction('assets','readwrite'), store = tx.objectStore('assets'), get=store.get(key);let total=diskBytes;
      get.onsuccess=()=>{const old=get.result;total+=blob.size-(old?.size||old?.blob?.size||0);store.put({key,blob,size:blob.size,used:Date.now()});diskWrites++;
        if(total<=DISK_LIMIT)return;
        const cursorReq=store.index('used').openCursor();cursorReq.onsuccess=()=>{const cursor=cursorReq.result;if(!cursor||total<=DISK_LOW_WATER)return;const row=cursor.value;if(row.key!==key){total-=row.size||row.blob?.size||0;cursor.delete();diskEvictions++;}cursor.continue();};
      };
      tx.oncomplete=()=>{diskBytes=Math.max(0,total);resolve();};tx.onerror=tx.onabort=()=>{if(diskEnabled)diag('warn','cache.write_failed',failureMetadata(tx.error));diskEnabled=false;resolve();};
    });
  }).catch(error=>{if(diskEnabled)diag('warn','cache.write_failed',failureMetadata(error));diskEnabled=false;}).finally(release);
}
function hideToast(){
 const notice=$('toast');
 clearTimeout(toastTimer);
 delete notice.dataset.rejectedAction;
 notice.hidePopover?.();notice.hidden=true;
}
function toast(message,failed=false,rejectedAction='') {
 const notice=$('toast'),text=actionFeedback(message);
 notice.dataset.rejectedAction=rejectedAction;
 notice.toggleAttribute('data-error',failed===true||text!==message);
 notice.textContent=text;
 notice.hidden=false;
 if(notice.showPopover&&!notice.matches(':popover-open'))notice.showPopover();
 clearTimeout(toastTimer);
 toastTimer=setTimeout(hideToast,5000);
}
function applyImageMemorySetting(value,persist=true){
  if(!IMAGE_MEMORY_SETTINGS.has(value))value='auto';
  imageMemorySetting=value;memoryLimit=resolveImageMemoryBudgetMiB(navigator.deviceMemory,value)*MIB;assetLimit=memoryLimit-ARTWORK_LIMIT;
  const budgetSelect=$('imageCacheBudget'),autoBudget=resolveImageMemoryBudgetMiB(navigator.deviceMemory,'auto');
  budgetSelect.querySelector('option[value="auto"]').textContent=`Auto (${autoBudget} MiB)`;budgetSelect.value=value;budgetSelect.title=value==='auto'?`Auto: ${memoryLimit/MIB} MiB`:`Лимит: ${memoryLimit/MIB} MiB`;
  if(persist){try{localStorage.setItem(IMAGE_MEMORY_SETTING_KEY,value);}catch{toast('Браузер не сохранил настройку RAM-кэша.');}}
  trimImages();dirty=true;
}
applyImageMemorySetting(imageMemorySetting,false);
$('imageCacheBudget').onchange=()=>applyImageMemorySetting($('imageCacheBudget').value);
function campaignHeaders(){
  if(!credentials)return {};
  const authorization=credentials.key?`Bearer ${credentials.key}`:`Atlas-Member ${credentials.member}`;
  return {Authorization:authorization};
}
function campaignStorageID(){return credentials.key||credentials.member;}
async function api(path,body,raw=false,signal) {
  const headers=campaignHeaders();
  if(!raw)headers['Content-Type']='application/json';
  const res=await diagnosticFetch(path,{method:'POST',headers,body:raw?body:JSON.stringify(body),signal});
  if(!res.ok)throw new Error(await res.text());return res.json();
}
const screens=screenHistory(window,canLeaveScreen,restoreScreen);
const lobby=initCampaignLobby({fetch:diagnosticFetch,enter,toast,leave:leaveCampaign,onCampaigns:restoreCampaign,onReady:()=>diceAnimator.warmup(),onLogout:()=>diceAnimator.cancel()});
bindCampaignSnapshots({fetch:diagnosticFetch,enter,download:downloadDefinitionsFile});
$('invite').onclick=()=>{
 if(!canLeaveScreen(()=>$('invite').click()))return;
 $('campaignMenu').open=false;lobby.showSceneAccess('inv');
};
function updateSimulation(){
 const paused=!!campaign?.simulation?.paused;
 $('simulationPause').hidden=!paused;
 if(paused){
  resetTokenControls();
  if(drag?.type==='token'||drag?.type==='vision')drag=null;
  discardMovement(()=>true);
  npcPlayback.pause();visuals.clear();movingTokens.clear();dirty=true;
 }
 scenes.refreshSimulation();
 settingsCenter?.refresh('simulation');
}
function editSceneCard(scene){
 const current=credentials;
 if(!current)return;
 const all=campaign?.simulation?.settings?.scope==='all',background=campaign?.simulation?.scenes?.[scene?.id]?.background;
 const extra=`<label class="check"><input type="checkbox" name="background" ${background?'checked':''} ${all?'disabled':''}>Симулировать в отсутствие участников</label>
  <p class="muted">${all?'Выбрана симуляция всех сцен. Индивидуальный выбор сохранится.':'Разрешение действует, пока кампания активна.'}</p>`;
 coverEditor({item:scene,campaign:current,scene:true,extra,async submit({name,cover,file,published},form){
  if(file)({cover}=await uploadCover(diagnosticFetch,current,file));
  if(current!==credentials||!isGM(campaign?.you))throw new Error('Доступ к кампании изменился');
  if(!queueCommand(scene?'sceneUpdate':'sceneCreate',{...(scene&&{sceneId:scene.id}),sceneName:name,sceneCover:cover,published,...(!all&&{background:form.elements.background.checked})})){
   throw new Error('Не удалось отправить изменение сцены');
  }
 }});
}
function restoreCampaign(available){
 const {session,scene}=screens.current;
 if(!session||credentials)return;
 const access=available.get(session);
 if(access?.key||access?.member)enter(access,scene);
 else screens.visit('','',true);
}
function enter(c,sceneID=''){
 closeMenu();scenes.showHome();
 screens.visit(c.session,sceneID);
 desiredSceneID=sceneID;
 void diceAnimator.warmup();resourceDefinitionRegistry=null;credentials=c;loadControlPreferences();visionVisual=DEFAULT_VISION_VISUAL;visionVisualRevision=-1;entityReveals.clear();try{showCharacterIDs=localStorage.getItem(characterIDStorageKey())==='1';}catch{showCharacterIDs=false;}stopped=false;initOutbox();if(stopped)return;$('lobby').hidden=true;$('app').hidden=false;resize();connect();}
function send(value){
 if(socket?.readyState!==WebSocket.OPEN)return false;
 if(value.type==='actionExecute'&&!state&&desiredSceneID===value.sceneId)return false;
 if(CONTENT_COMMANDS.has(value.type)&&!value.sceneId){if(!state?.scene?.id)return false;value={...value,sceneId:state.scene.id};}
 if(value.type==='move'){value={...value,client:positionOutbox.data.client,after:positionOutbox.data.seq,previewRevision:state?.previewRevision||0};}
 if(value.type==='visionDirectionPreview'){if(!positionOutbox)return false;value={...value,client:positionOutbox.data.client,after:positionOutbox.data.seq,previewRevision:state?.previewRevision||0};}
 renderDiagnostics.transmit(value.type,JSON.stringify(value),value.token||value.seq||value.type==='diagnosticPing'?value:undefined);return true;
}
function refreshPreviewFog(){
 const button=$('previewFog'),view=state?.vision;
 button.hidden=!state?.playerPreview;
 button.disabled=!!previewSwitchPending||!(view?.fog||view?.previewFogDisabled);
 button.setAttribute('aria-pressed',String(!!view?.fog));
 button.title=view?.fog?'Не учитывать туман войны в предпросмотре':view?.previewFogDisabled?'Учитывать туман войны в предпросмотре':'Туман войны выключен для этой сцены';
}
$('previewFog').onclick=()=>{
 if(!state?.playerPreview||previewSwitchPending)return;
 send({type:'previewFog',sceneId:state.scene.id,previewRevision:state.previewRevision,enabled:!state.vision?.fog});
};
function renderInteractionMode(){
 $('sceneExit').hidden=!state?.scene;
 refreshPreviewFog();
 const authorized=isGM(state?.you||campaign?.you),preview=!!state?.playerPreview,pending=!!previewSwitchPending;
 const traceWasEnabled=actionTraceJournal.enabled;actionTraceJournal.setContext(state?.scene?.id||'',authorized&&!preview);if(traceWasEnabled!==actionTraceJournal.enabled)dice.refreshPresentation();updateJournalHistoryButton();$('technicalLogGMTrace').hidden=!actionTraceJournal.enabled;
 playerDetailsToggle.hidden=authorized||!state?.scene;playerDetailsToggle.classList.toggle('active',playerDetails);playerDetailsToggle.setAttribute('aria-pressed',String(playerDetails));
 $('viewMode').hidden=!authorized||!state?.scene;$('gmView').classList.toggle('active',authorized&&!preview);$('playerView').classList.toggle('active',authorized&&preview);$('gmView').disabled=pending;$('playerView').disabled=pending;$('viewMode').classList.toggle('pending',pending);
 if(state||campaign){$('roleBadge').textContent=authorized?(preview?'Ведущий · Player View':'Ведущий'):'Игрок';$('roleAvatar').textContent=authorized?'ГМ':'И';}
 document.querySelectorAll('.gm').forEach(el=>el.hidden=!authorized||!!state&&!isEditorView()&&!el.classList.contains('preview-always'));
 coordinateToggle.hidden=!isEditorView();
 if(coordinateToggle.hidden)cursorCoordinates.toggle(false);
 $('bestiaryToggle').hidden=$('objectPresetsToggle').hidden=!isEditorView();if(!isEditorView()){closeBestiary();closeObjectPresets();objectPresetEditor.reset();if(directSheetID){directSheetID='';syncCharacterWatch();}}$('mediaLibraryToggle').hidden=!isEditorView();$('assetAreaTool').hidden=!isEditorView();if(!isEditorView())setAssetAreaTool(false);mediaLibrary.updateContext();
 if(state&&!isEditorView())closeTokenCreatePanel();
 if(!isEditorView()&&npcManager.opened)npcManager.close();
 sceneUI?.sync({gm:isEditorView(),pending,scene:state?.scene?.id,preview,combat:state?.initiative?.inCombat});
 workspaceMenus?.sync();
 characterIDToggle.classList.toggle('active',characterIDsEnabled());characterIDToggle.setAttribute('aria-pressed',String(characterIDsEnabled()));
}
function clearBuildInteraction(){
 obstacleEditor.reset();
 resetMapPan();
 if(drag?.combat)endDrag(false);else if(drag?.type==='token'||drag?.type==='element'||drag?.type==='assetGroup')endDrag(true);else drag=null;
 clearTimeout(elementAutosaveTimer);elementAutosaveTimer=null;if(selectedElement)elementDrafts.delete(selectedElement);
 definitionsEditor.close();
 selectedAssets.clear();assetClipboard=null;setAssetAreaTool(false);selectedElement=null;selectedTransition='';transitionDraft=null;transitionCursor=null;walkableTool='';renderBoundsTool='';areaEditor.setTool('','');
}
function attemptPreviewSwitch(){
 clearTimeout(previewSwitchTimer);previewSwitchTimer=null;const target=previewSwitchPending;if(!target||target.sent||!state?.scene?.id)return;
 if(positionOutbox?.inflight||positionOutbox?.data.queue.length||outbox?.data.queue.some(actorCommandPending)){previewSwitchTimer=setTimeout(attemptPreviewSwitch,50);return;}
 if(send({type:'playerPreview',sceneId:state.scene.id,enabled:target.enabled})){target.sent=true;renderInteractionMode();}else previewSwitchTimer=setTimeout(attemptPreviewSwitch,250);
}
function requestPlayerPreview(enabled){
 if(!state?.scene?.id||!isGM(state.you)||previewSwitchPending||!!state.playerPreview===enabled)return;
 sceneUI.rememberView();
 clearBuildInteraction();hideAreaInspection();mechanicEditor.close(true);preferredPlayerPreview=enabled;previewSwitchPending={enabled,sent:false};renderPanels();attemptPreviewSwitch();dirty=true;
}
$('gmView').onclick=()=>requestPlayerPreview(false);
$('playerView').onclick=()=>requestPlayerPreview(true);
characterIDToggle.onclick=()=>{if(!isGM(state?.you||campaign?.you))return;showCharacterIDs=!showCharacterIDs;try{localStorage.setItem(characterIDStorageKey(),showCharacterIDs?'1':'0');}catch{}renderInteractionMode();renderCharacterPanel();dirty=true;};
function viewportStorageKey(sceneID){return `atlas-viewport-v1/${credentials.session}/${campaignStorageID()}/${sceneID}`;}
function activeTokenStorageKey(sceneID){return `atlas-active-token-v1/${credentials.session}/${campaignStorageID()}/${sceneID}`;}
function characterIDStorageKey(){return `atlas-character-ids-v1/${credentials.session}/${campaignStorageID()}`;}
function characterIDsEnabled(){return showCharacterIDs&&isGM(state?.you||campaign?.you);}
function characterDisplayTitle(name,characterID){return characterIDsEnabled()&&characterID?`[${shortCharacterID(characterID)}] ${name}`:name;}
function readSavedActiveToken(sceneID){try{return localStorage.getItem(activeTokenStorageKey(sceneID))||'';}catch{return '';}}
function rememberActiveToken(sceneID,tokenID){try{if(tokenID)localStorage.setItem(activeTokenStorageKey(sceneID),tokenID);else localStorage.removeItem(activeTokenStorageKey(sceneID));}catch{}}
function readSavedViewport(sceneID){
 try{
  const saved=JSON.parse(localStorage.getItem(viewportStorageKey(sceneID))||'null');
  if(!saved||saved.map!==''||![saved.cx,saved.cy,saved.scale].every(Number.isFinite)||saved.scale<.015||saved.scale>4)return null;
  const {cx,cy,scale}=saved;
  return {cx,cy,scale,floorId:typeof saved.floorId==='string'?saved.floorId:''};
 }catch{return null;}
}
function saveViewportNow(){
 clearTimeout(viewportSaveTimer);viewportSaveTimer=null;
 if(!viewportSaveDirty||!sceneCameraInitialized||!state?.scene?.id||!credentials)return;
 try{
  const saved={...cameraCenter(camera,workspaceSize),map:'',floorId:currentFloorID};
  localStorage.setItem(viewportStorageKey(state.scene.id),JSON.stringify(saved));
  viewportSaveDirty=false;viewportLastSave=Date.now();
 }catch{}
}
function scheduleViewportSave(){if(!state?.scene?.id)return;viewportSaveDirty=true;if(viewportSaveTimer)return;const delay=Math.max(0,VIEWPORT_SAVE_INTERVAL-(Date.now()-viewportLastSave));viewportSaveTimer=setTimeout(()=>{viewportSaveTimer=null;saveViewportNow();},delay);}
function initializeSceneCamera(snapshot,floorId,saved){
 const restore=saved&&(!saved.floorId||saved.floorId===floorId);
 let center=saved;
 if(!restore){
  const bounds=floorCameraBounds(snapshot,floorId),entry=snapshot.entry;
  const fitScale=bounds?Math.min(2,(viewport.w-70)/bounds.width,(viewport.h-70)/bounds.height):INITIAL_SCENE_SCALE;
  const regionScale=Math.max(viewport.w,viewport.h)*(1+REGION_PREFETCH*2)/INITIAL_REGION_WORLD_SPAN;
  center={
   cx:entry?.x??(bounds?(bounds.left+bounds.right)/2:0),
   cy:entry?.y??(bounds?(bounds.top+bounds.bottom)/2:0),
   scale:Math.min(2,Math.max(INITIAL_SCENE_SCALE,regionScale,fitScale))
  };
 }
 camera=cameraFromCenter(center,restore?workspaceSize:viewport);sceneCameraInitialized=true;
 viewportLastSave=Date.now();dirty=true;
 if(saved?.floorId!==floorId)scheduleViewportSave();
}
window.addEventListener('pagehide',saveViewportNow);
document.addEventListener('visibilitychange',()=>{if(document.hidden){resetMapPan();saveViewportNow();}});
function regionContains(region,view){return !!region&&region.left<=view.left&&region.top<=view.top&&region.right>=view.right&&region.bottom>=view.bottom;}
function hybridPlayerVision(){return !!state?.vision?.predictionGeometryPublic&&!isEditorView();}
function boundedRegion(view){return scenePrefetchRegion(view,MAX_REGION_SPAN,hybridPlayerVision());}
function regionTooLarge(region,view){return !!region&&((region.right-region.left)>(view.right-view.left)*4||(region.bottom-region.top)>(view.bottom-view.top)*4);}
function ensureSceneRegion(view){
 if(transitionFollow){
  if(transitionFollow.target.floorId!==currentFloorID)return;
  view=transitionFollow.view;
 }
 if(!state?.scene?.id||!view){regionShrinkAt=Infinity;return;}
 const now=performance.now();
 if(regionZoomScale!==camera.scale){regionZoomScale=camera.scale;regionLastZoomAt=now;}
 if(regionInFlight||pendingActiveSwitch||previewSwitchPending){regionShrinkAt=Infinity;return;}
 const covered=regionContains(state.region,view),tooLarge=regionTooLarge(state.region,view);
 const guardCovered=!hybridPlayerVision()||regionContains(state.region,scenePrefetchGuard(view,MAX_REGION_SPAN));
 if(covered&&!tooLarge&&guardCovered){regionShrinkAt=Infinity;return;}
 // Expansion is immediate; shrinking an already covered region can wait
 // for the wheel gesture to settle, avoiding redundant network requests.
 if(covered&&now<regionLastZoomAt+150){regionShrinkAt=regionLastZoomAt+150;return;}
 regionShrinkAt=Infinity;
 const region=boundedRegion(view);if(send({type:'view',sceneId:state.scene.id,viewFloorId:currentFloorID,region}))regionInFlight=true;
}
function currentViewRegion(){return {left:camera.x,top:camera.y,right:camera.x+viewport.w/camera.scale,bottom:camera.y+viewport.h/camera.scale};}
function pruneAssetMetadata(assetID){if(!assetID)return;for(const token of Object.values(state?.tokens||{}))if(token.asset===assetID)return;for(const element of Object.values(state?.elements||{}))if(element.assetId===assetID)return;delete state.assets?.[assetID];}
function canLeaveScreen(retry){
 if(outbox?.data.queue.some(command=>command.type==='actionExecute')){
  toast('Дождитесь подтверждения действия');
  return false;
 }
 if(settingsCenter&&!settingsCenter.close())return false;
 return confirmLeaveEdit(retry);
}
function restoreScreen({session,scene}){
 // Keep the connection and asset cache within one campaign. Cross-campaign
 // navigation starts with a fresh auth/status and no previous campaign data.
 if(session!==(credentials?.session||'')){
  saveViewportNow();stopped=true;socket?.close();location.reload();
  return;
 }
 if(!session)return;
 for(const menu of headerMenus)menu.open=false;
 if(scene&&(!campaign||campaign.scenes.some(item=>item.id===scene))){
  if(!campaign)desiredSceneID=scene;
  else if(state?.scene?.id!==scene)subscribeScene(scene);
  return;
 }
 if(scene)screens.visit(session,'',true);
 desiredSceneID='';
 clearSceneState();
 if(campaign){scenes.showHome();send({type:'subscribe',sceneId:''});}
}
function openScene(sceneID){
 if(!sceneID||desiredSceneID===sceneID||!canLeaveScreen(()=>openScene(sceneID)))return;
 screens.visit(credentials.session,sceneID);
 subscribeScene(sceneID);
}
function subscribeScene(sceneID,preserveCharacterWatch=false){
 desiredSceneID=sceneID;clearSceneState(preserveCharacterWatch);setConnectionStatus('Открываем сцену…');
 openingViewport=readSavedViewport(sceneID);
 const gm=isGM(campaign?.you),viewFloorId=gm&&!preferredPlayerPreview?openingViewport?.floorId||undefined:undefined;
 send({type:'subscribe',sceneId:sceneID,activeTokenId:readSavedActiveToken(sceneID),playerDetails,viewFloorId,enabled:gm?preferredPlayerPreview:undefined});
}
function goCampaignHome(){
 if(!desiredSceneID||!canLeaveScreen(goCampaignHome))return;
 screens.visit(credentials.session);
 restoreScreen(screens.current);
}
function connect(){
 npcPlayback.clear();npcPlayback.clock.reset();
 resetMapPan();
 mapTools.reset();
 closeBestiary();closeObjectPresets();objectPresetEditor.reset();mediaLibrary.closeAll();mechanicEditor.close(true);clearActionPresentation();actionVisualGate.clear();objectReactionGate.clear();impactGate.clear();actionImpacts.clear();areaBursts.clear();displayUpdateSeq.clear();combatHudUpdateSeq.applied=++combatHudUpdateSeq.received;characterWatchNeedsResume=true;
 if(stopped)return;scenes.setConnected(false);diag('info','websocket.connecting',{attempt:retry,campaign:credentials?.session});saveViewportNow();clearTimeout(reconnectTimer);storageDegraded='';updateCommandStatus();setConnectionStatus('Подключение…',false);state=null;regionInFlight=false;regionZoomScale=null;regionLastZoomAt=-Infinity;regionShrinkAt=Infinity;sceneCameraInitialized=false;outboxNeedsResume=true;
 socket=new WebSocket(`${location.protocol==='https:'?'wss':'ws'}://${location.host}/ws`);
 socket.onopen=()=>{if(socket!==connection)return;diag('info','websocket.open');clearTimeout(campaignSnapshotTimer);campaignSnapshotTimer=setTimeout(()=>{diag('warn','campaign.snapshot_timeout',{campaign:credentials.session,duration_ms:10000});scenes.setSlow();},10000);const {session,key,member}=credentials;socket.send(JSON.stringify({session,key,member,npcPlanDelta:'v1'}));};
 const connection=socket;
 let firstCampaignSnapshot=true;
 const incoming=renderDiagnostics.attach((msg,received)=>{
  if(socket!==connection||connection.readyState!==WebSocket.OPEN)return;
  const started=performance.now();renderDiagnostics.dispatched(received);handleMessage(msg,received,started);
  const dispatchMS=performance.now()-started;
  renderDiagnostics.sample('ws_dispatch_ms',dispatchMS);
  if(npcManager.report.active)npcManager.report.dispatch(msg.type,dispatchMS);
  if(msg.type==='snapshot'&&state===msg)renderDiagnostics.projection(msg,received,performance.now()-started,state.vision);
 },()=>connection.close(),({type,message,command})=>{
  if(socket!==connection||connection.readyState!==WebSocket.OPEN)return;
  const wire=npcRecording.wire;
  try{connection.send(message);}catch(error){if(wire)wire.sendErrors++;throw error;}
  if(command&&wire)wire.sent(command,performance.now());
  bytesOut+=message.length;renderDiagnostics.sent(type,message.length);
 });
 socket.onmessage=e=>{
  if(socket!==connection||connection.readyState!==WebSocket.OPEN)return;
  const received=performance.now();bytesIn+=e.data.length;let msg;try{msg=JSON.parse(e.data);}catch(error){diag('error','websocket.invalid_json',{error_type:error?.name,bytes:e.data.length});connection.close();return;}
  if(npcRecording.receive(msg,received))return;
  renderDiagnostics.receive(msg,received,e.data.length,performance.now()-received);
  if(msg.type==='fogPatch'&&renderDiagnostics.recording)renderDiagnostics.sample('fog_message_chars',e.data.length);
  if(msg.type==='diagnosticPong'){renderDiagnostics.pong(msg,received);return;}
  if(msg.type==='npcDiagnostics'){npcManager.report.receive(msg,received);return;}
  if(msg.type==='npcClock'){npcPlayback.clock.pong(msg,received);return;}
  incoming.push(msg,received,e.data.length);
 };
 const handleMessage=(msg,received,dispatchedAt)=>{
  if(handleEmote(msg)||mapTools.handle(msg))return;
  if(msg.type==='reactionNotice'){if(state?.scene?.id===msg.sceneId)showActionNotification(msg.message,msg.afterRollId);return;}
  if(msg.type==='movementPreview'){
   const g=drag,request=g?.crossingRequest;if(!g?.combat||!request||msg.sceneId!==g.sceneId||msg.nonce!==request.nonce)return;
   g.crossingRequest=null;if(!acceptMovementCrossingPreview(state,g,request,msg))return;
   g.movementStatus=movementStatus(state,g,characterWatch.snapshot,currentFloorID);dirty=true;
   if(g.commitWhenPreview&&g.movementStatus.reason!=='Расчёт пространственных эффектов'){g.commitWhenPreview=0;endDrag(true);}return;
  }
  if(msg.type==='areaState'){
   if(state?.scene?.id!==msg.sceneId)return;
   if(npcManager.report.active&&Array.isArray(msg.areas)&&msg.areas.length!==(state.areas?.length||0))npcManager.report.event('Областей в сообщении · '+msg.areas.length);
   const sequence=++areaUpdateReceived,areas=areaProjection.accept(msg.areas);
   if(actionTargetPicker.request?.recheck)actionTargetPicker.request.recheck.areasChanged=true;
   const apply=()=>{
    if(state?.scene?.id!==msg.sceneId||sequence<=areaUpdateApplied)return;
    areaUpdateApplied=sequence;
    if(msg.executionId){
     const previous=new Set((state.areas||[]).map(area=>area.id));
     for(const area of areas)if(!previous.has(area.id)&&area.floorId===currentFloorID){areaBursts.add({...area,executionId:msg.executionId},performance.now());}
    }
    state.areas=areas;acceptMovementGuides(msg);if(drag?.combat&&state.movementAreas?.complete!==true)invalidateCrossingPreview();mapTools.refreshUI();if(!areaInspectTip.hidden)refreshPresentationPointer(objectPresentation.alt);objectPresentation.refreshTokenEffects();dirty=true;
   };
   if(!actionVisualGate.defer(msg.executionId,apply))apply();
   return;
  }
  if(msg.type==='combatHud'){receiveCombatHud(()=>state,combatHudUpdateSeq,actionVisualGate,msg,()=>mapTools.refreshCombatHUD());return;}
  if(msg.type==='initiativePosition'){
   if(state?.scene?.id===msg.sceneId&&state.initiative?.active===msg.tokenId&&state.initiative?.turnIndicator==='arrow'){
    state.initiative.activePosition=msg.position;dirty=true;
   }
   return;
  }
  if(msg.type==='obstacleFloor'){
   if(state?.scene?.id!==msg.sceneId||!state.floors?.[msg.floorId])return;
   state.floors[msg.floorId]={...state.floors[msg.floorId],geometryRevision:msg.geometryRevision};
   state.revision=msg.revision;
   if(msg.floorId===currentFloorID&&msg.actionDoors)state.actionDoors=msg.actionDoors;
 if(msg.floorId===currentFloorID&&msg.actionHints)state.actionHints=msg.actionHints;
   if(msg.floorId===currentFloorID)acceptMovementGuides(msg);
   if(msg.obstacles&&msg.floorId===currentFloorID){
    const before=state.obstacles,after=msg.obstacles;
    if(before?.floorId===after.floorId&&before.version===after.version)after.edges=before.edges;
    state.obstacles=after;
    if(drag?.type==='token')drag.pointerDirty=true;
   }
   obstacleEditor.refresh();areaEditor.sync();refreshEditorHistory();cancelStaleMovement();refreshMovementSheet();dirty=true;
   return;
  }
  if(msg.type==='wallNavigation'){
   if(state?.scene.id===msg.sceneId){
    state.wallEditing=msg.phase!=='ready';
    if(state.wallEditing){resetTokenControls();discardMovement(()=>true);visuals.clear();movingTokens.clear();npcPlayback.clear();}
    dirty=true;
   }
   return;
  }
  if(msg.type==='mapState'){
   if(state?.scene?.id===msg.sceneId){
    hideAreaInspection();
    const priorUnit=state.mapTools?.unit,priorInitiative=state.initiative;
    const snapshot=sheetSnapshot(),token=snapshot&&actionActorToken(snapshot),priorError=combatTokenError(state,token);
    if(motionVersionChanged(priorInitiative,msg.initiative))resetPlayback();
    acceptMovementGuides(msg);state.mapTools=msg.mapTools;state.initiative=msg.initiative;actionProgressPanel.setManeuver(state.initiative?.maneuver,state.initiative?.preparations,state.initiative?.turnActions);if(actionTargetPicker.request?.preparation&&actionTargetPicker.request.preparation.turnId!==state.initiative?.turnId)actionTargetPicker.close();combatHudUpdateSeq.applied=++combatHudUpdateSeq.received;state.combatHud=msg.combatHud;
    if(msg.combatSettings!==undefined)state.combatSettings=msg.combatSettings;
   if(priorInitiative?.inCombat!==state.initiative?.inCombat)sceneUI.updateIndicators(state.initiative?.inCombat);
    const unitChanged=priorUnit!==state.mapTools?.unit;
    if(snapshot&&(unitChanged||priorError!==combatTokenError(state,token)||priorInitiative?.inCombat!==state.initiative?.inCombat||priorInitiative?.settingsRevision!==state.initiative?.settingsRevision||priorInitiative?.actionRollMode!==state.initiative?.actionRollMode||actionCardsChanged(priorInitiative,state.initiative)))renderCharacterPanel();
    else if(token&&priorInitiative?.active!==state.initiative?.active)refreshCharacterCombatNotice(sheetSnapshot());
    cancelStaleMovement();
    if(unitChanged){refreshMovementSheet();if(!snapshot)actionProgressPanel.render();}
    if(Number.isSafeInteger(msg.revision))state.revision=Math.max(state.revision,msg.revision);
    $('revision').textContent=`Ревизия ${state.revision}`;mapTools.refreshUI();settingsCenter.refresh('map','access','combat');objectPresentation.refreshTokenEffects();dirty=true;
   }
   return;
  }
  if(msg.type==='bestiaryChanged'){bestiary.changed();return;}
  if(msg.type==='generationResult'){bestiary.api.result(msg);return;}
  if(msg.type==='mediaLibraryChanged'){mediaLibrary.changed(msg.revision);return;}
  if(msg.type==='commandDeferred'){deferNPCCommand(msg,connection);return;}
  if(msg.type==='fatal'){diag('error','protocol.fatal_reason',{server_reason:msg.diagnosticReason||'unclassified_error'});fatal(msg.message,'protocol.fatal');return;}
  if(msg.type==='ack'){const position=msg.client===positionOutbox?.data.client,target=position?positionOutbox:outbox;if(msg.client!==target?.data.client||msg.seq!==target?.data.queue[0]?.seq){diag('warn','command.unexpected_ack',{client:msg.client,seq:msg.seq});return;}clearTimeout(position?positionCommandTimer:commandTimer);try{const obstacleAck=target.data.queue[0]?.type==='patchObstacles';target.ack(msg);if(obstacleAck)obstacleEditor.ack(msg.error);refreshEditorHistory();}catch(e){fatal('Не удалось сохранить очередь команд в браузере','outbox.ack_failed',e);}return;}
  if(msg.type==='saveError'){diag('error','command.save_failed',{client:msg.client,seq:msg.seq,server_reason:msg.diagnosticReason||'unclassified_error'});const position=msg.client===positionOutbox?.data.client,target=position?positionOutbox:outbox;clearTimeout(position?positionCommandTimer:commandTimer);commitStatus(msg.message);if(position){clearTimeout(positionSaveRetry);positionSaveRetry=setTimeout(()=>target.retry(),2000);}else{clearTimeout(saveRetry);saveRetry=setTimeout(()=>target.retry(),2000);}return;}
  if(msg.type==='storageError'){diag('error','storage.degraded',{server_reason:msg.diagnosticReason||'unclassified_error'});const wasDegraded=!!storageDegraded;storageDegraded=msg.message||'Сервер временно не может сохранять изменения на диск';updateCommandStatus();if(!wasDegraded)toast(storageDegraded);return;}
  if(msg.type==='storageRecovered'){diag('info','storage.recovered');storageDegraded='';updateCommandStatus();return;}
  if(characterWatch.receive(msg,(id,apply)=>actionVisualGate.defer(id,apply),id=>actionVisualGate.release(id)))return;
  if(msg.type==='spatialHints'){
   if(state?.scene?.id===msg.sceneId&&currentFloorID===msg.floorId){state.actionHints=msg.actionHints;dirty=true;}
   return;
  }
  if(msg.type==='registryChanged'){
   syncAppearanceCatalog(msg.appearanceCatalog);
   if(state&&msg.obstacleSceneId===state.scene.id&&msg.actionHints){state.actionHints=msg.actionHints;dirty=true;}
   visionProbe=null;if(state)acceptMovementGuides(msg);
   if(state&&msg.obstacleSceneId===state.scene.id&&msg.obstacleCollision?.floorId===currentFloorID){
    const collision=msg.obstacleCollision;
    const changedEdges=collision.version!==state.obstacles?.version||collision.floorId!==state.obstacles?.floorId;
    state.obstacles={...state.obstacles,...collision,lines:collision.lines||[],edges:changedEdges?collision.edges:state.obstacles?.edges};
    if(changedEdges&&drag?.type==='token')drag.pointerDirty=true;dirty=true;
   }
   if(state){state.registryRevision=msg.registryRevision;cancelStaleMovement();if(isEditorView()){state.obstaclePresets=msg.obstaclePresets;state.obstacleOptions=msg.obstacleOptions;obstacleEditor.refresh();}}
   bestiary.changed();objectPresets.refresh();objectPresetEditor.refresh();void presetRegistryChanged(msg.registryRevision);if(state&&isEditorView()){state.manualAreaOptions=msg.manualAreaOptions||[];mapTools.refreshUI();}objectEditor.refresh();resourceDefinitionRegistry=null;actionDefinitionRegistry=null;if(isGM(state?.you||campaign?.you)){if(characterMechanicsOpen)refreshResourceDefinitions();refreshCharacterCatalog();settingsCenter.registryChanged();}return;}
  if(msg.type==='visionVisualChanged'){acceptVisionVisual(msg.visionVisual,msg.campaignRevision);if(campaign)campaign.campaignRevision=Math.max(campaign.campaignRevision||0,msg.campaignRevision);return;}
  if(msg.type==='objectGlowChanged'){if(campaign){campaign.objectGlow=msg.objectGlow;campaign.campaignRevision=msg.campaignRevision;}if(state){state.objectGlow=msg.objectGlow;dirty=true;}settingsCenter.refresh('objects');return;}
  if(objectPresentation.handle(msg))return;
  if(msg.type==='resourceOverlayConfigChanged'){if(state&&msg.combatSettings!==undefined){state.combatSettings=msg.combatSettings;if(isEditorView()&&characterWatch.snapshot)renderCharacterPanel();}if(campaign){campaign.resourceOverlays=msg.resourceOverlays||[];campaign.resourceOverlayDefinitions=msg.resourceOverlayDefinitions||{};}if(state){state.resourceOverlays=msg.resourceOverlays||[];state.resourceOverlayDefinitions=msg.resourceOverlayDefinitions||{};state.characterDisplays=msg.characterDisplays||{};displayUpdateSeq.clear();cancelStaleMovement();mapTools.refreshUI();dirty=true;}resourceOverlayEditor.onRemote(msg.resourceOverlays||[],msg.resourceOverlayDefinitions||{});return;}
  if(msg.type==='characterDisplayChanged'){receiveCharacterDisplay(()=>state,displayUpdateSeq,actionVisualGate,msg,()=>{
   if(msg.display?.combatStatus?.block){
    const anchor=actionVisualGate.movement.get(msg.executionId)?.tokenId;
    for(const id of movingTokens){
     const t=state.tokens[id],v=visuals.get(id);
     if(t?.characterInstanceId!==msg.characterId||!v)continue;
     if(id===anchor){
      // Only the already accepted prefix leading to this stop may finish.
      if(v.remotePositions)v.remotePositions.final=true;
     }else{
      visuals.delete(id);confirmedCombatMoves.delete(id);
     }
    }
   }
   if(state?.initiative?.inCombat&&sheetSnapshot()?.characterId===msg.characterId){
    const sheet=sheetSnapshot(),reason=combatTokenError(state,actionActorToken(sheet));
    if(reason!==$('characterCombatNotice').dataset.block)renderCharacterPanel();
    else refreshCharacterCombatNotice(sheet);
   }
   cancelStaleMovement();dirty=true;
  },()=>{objectPresentation.refreshTokenEffects(msg.characterId);dirty=true;});
   const recheck=actionTargetPicker.request?.recheck;
   if(recheck&&msg.sceneId===state?.scene.id&&displayUpdateSeq.has(msg.characterId))recheck.updates.add(displayUpdateSeq.get(msg.characterId));
   return;
  }
  if(msg.type==='presence'&&state){
   if(msg.member)state.members[msg.member.id]=msg.member;
   if(msg.member)state.online[msg.member.id]=!!msg.online;
   renderMembers();if(selected)fillProperties();return;
  }
  if(msg.type==='combatHistory'){
   if(state?.scene.id===msg.sceneId){
    state.battleContext=msg.battleContext;
    state.combatHistory=isEditorView()?msg.history:null;
    mapTools.combatTracker.refreshPrevious();
    refreshCombatHistory();
   }
   return;
  }
  if(msg.type==='editorHistory'){
   if(isEditorView()&&state.scene.id===msg.sceneId){state.editorHistory=msg.history;refreshEditorHistory();}
   return;
  }
  if(msg.type==='simulation'){
   if(!campaign)return;
   campaign.simulation=msg.simulation;
   updateSimulation();
   return;
  }
  if(msg.type==='campaignSnapshot'){
   const resumeScene=firstCampaignSnapshot;
   firstCampaignSnapshot=false;
   npcPlayback.clock.ping(performance.now(),send);
   journal.setContext({campaign:msg.id,role:isGM(msg.you)?'gm':'player',campaign_revision:msg.campaignRevision,registry_revision:msg.registryRevision});
   clearTimeout(campaignSnapshotTimer);
   diag('info','campaign.snapshot.received',{campaign:msg.id,revision:msg.campaignRevision,scenes:msg.scenes?.length});campaign=msg;acceptVisionVisual(msg.visionVisual,msg.visionVisualRevision);campaign.visionVisual=visionVisual;scenes.update(campaign);updateSimulation();bestiary.changed();
   retry=0;setConnectionStatus('В сети',true);$('sessionTitle').textContent=msg.name;renderInteractionMode();
   definitionsEditor.setAuthorized(isGM(msg.you));if(isGM(msg.you)&&characterCatalogSession!==credentials.session){characterCatalogSession=credentials.session;refreshCharacterCatalog();}else if(!isGM(msg.you)){characterCatalogSession='';characterCatalog.clear();}
   if(outboxNeedsResume){outboxNeedsResume=false;outbox.reconnect();positionOutbox.reconnect();}
   const resumeCharacterWatch=characterWatchNeedsResume&&!!characterWatch.characterId;if(characterWatchNeedsResume){characterWatchNeedsResume=false;characterWatch.reconnect();}
   const active=state?.scene?.id,summary=msg.scenes.find(scene=>scene.id===active),accessible=id=>msg.scenes.some(scene=>scene.id===id);
   if(active&&summary){state.scene={...state.scene,name:summary.name,published:summary.published};workspaceMenus?.sync();scenes.showScene(state.scene);return;}
   if(active&&!accessible(active))desiredSceneID='';
   if(!state&&desiredSceneID&&accessible(desiredSceneID)){
    // A previous unsubscribe may still be returning its campaign snapshot.
    // Only the first snapshot on a new socket needs to restore a subscription.
    if(resumeScene)subscribeScene(desiredSceneID,resumeCharacterWatch);
    return;
   }
   screens.visit(credentials.session,'',true);
   desiredSceneID='';clearSceneState();scenes.showHome();
   return;
  }
  if(msg.type==='tokenCatalogUpsert'||msg.type==='tokenCatalogMove'||msg.type==='tokenCatalogDelete'){
   if(!state||msg.sceneId!==state.scene.id||!isEditorView())return;
   state.tokenCatalog=state.tokenCatalog||{};
   if(msg.type==='tokenCatalogDelete'){
    delete state.tokenCatalog[msg.id];removeTokenRow(msg.id);
    if(selected===msg.id)select(null);
    }else if(msg.type==='tokenCatalogMove'){
    const prior=state.tokenCatalog[msg.id];if(prior){const moved={...prior,x:msg.x,y:msg.y};state.tokenCatalog[msg.id]=moved;updateTokenRow(moved);}else send({type:'sync'});
    }else if(msg.locator){const prior=state.tokenCatalog[msg.id];acceptTokenTransition(prior,msg.locator);state.tokenCatalog[msg.id]=msg.locator;renderTokenList();if(selected===msg.id){fillProperties();if(prior?.characterInstanceId!==msg.locator.characterInstanceId){syncCharacterWatch();renderCharacterPanel();}}}
   if(Number.isSafeInteger(msg.revision))state.revision=msg.revision;
   if(msg.type!=='tokenCatalogMove'){bestiary.explorer.characters.placementsChanged();refreshVisionControls();npcManager.sync();if(state.initiative?.entries?.length)mapTools.combatTracker.refresh();}
   dirty=true;return;
  }
  if(msg.type==='tokenLocatorUpsert'||msg.type==='tokenLocatorMove'||msg.type==='tokenLocatorDelete'){
   if(!state||msg.sceneId!==state.scene.id||isEditorView())return;
   const prior=state.ownedTokens?.[msg.id];
   if(msg.type==='tokenLocatorDelete'){
    delete state.ownedTokens[msg.id];delete state.tokenListAvatars?.[msg.id];removeTokenRow(msg.id);
    if(drag?.type==='token'&&drag.id===msg.id)drag=null;
    if(selected===msg.id)select(null);
   }else if(msg.type==='tokenLocatorMove'){
    if(!prior){diag('warn','sync.token_locator_missing',{scene:state.scene.id,token:msg.id,reason:'missing_baseline'});send({type:'sync'});return;}
    const locator={...prior,x:msg.x,y:msg.y};state.ownedTokens[msg.id]=locator;updateTokenRow(locator);
   }else if(msg.locator){
    state.tokenListAvatars=state.tokenListAvatars||{};if(msg.avatarAssetId||msg.appearance)state.tokenListAvatars[msg.id]=msg.avatarAssetId||msg.appearance;else delete state.tokenListAvatars[msg.id];
    acceptTokenTransition(prior,msg.locator);
    state.ownedTokens[msg.id]=msg.locator;updateTokenRow(msg.locator);
   }
   if(Number.isSafeInteger(msg.revision))state.revision=msg.revision;
   refreshVisionControls();
   $('revision').textContent=`Ревизия ${state.revision}`;dirty=true;return;
  }
  if(msg.type==='snapshot'){
   if(!desiredSceneID||msg.scene.id!==desiredSceneID)return;
   const decisionUnitChanged=state?.scene.id===msg.scene.id&&state.mapTools?.unit!==msg.mapTools?.unit;
   syncAppearanceCatalog(msg.appearanceCatalog);
   acceptVisionVisual(msg.visionVisual,msg.visionVisualRevision);msg.visionVisual=visionVisual;
   const battleChanged=state?.scene.id===msg.scene.id&&state.battleContext!==msg.battleContext;
   if(battleChanged){
    resetTokenControls();actionTargetPicker.close();dice.disconnect();dice.actionPreviews.clear();clearActionPresentation();impactGate.clear();areaBursts.clear();
    spatialGuide.clear();visionPredictor.clear();visionFollow=null;
   }
   const resetMotion=battleChanged||!state||state.scene.id!==msg.scene.id||state.currentFloorId!==msg.currentFloorId||state.previewRevision!==msg.previewRevision||!!state.playerPreview!==!!msg.playerPreview||motionVersionChanged(state.initiative,msg.initiative);
   if(resetMotion)npcPlayback.clear();
   maneuverSight.clear();
   visionMemory.clear();visionMemory.accept(msg.memory);
   if(resetMotion){
    visuals.clear();movingTokens.clear();confirmedCombatMoves.clear();actionImpacts.clear();
    if(state&&motionVersionChanged(state.initiative,msg.initiative))resetTokenControls();
   }else{
    for(const [id,t] of Object.entries(msg.tokens)){
     const old=state.tokens[id];
     acceptRemoteTokenPosition(old,t,msg.motions?.[id],dispatchedAt,msg.initiative);
     acceptCombatAnimation(msg,old,t);
    }
    for(const id of confirmedCombatMoves.keys())if(!msg.tokens[id]||!msg.initiative?.inCombat)confirmedCombatMoves.delete(id);
   }
   delete msg.motions;entityReveals.clear();visionMask.polish.invalidate();
   if(msg.region==null)bestiary.changed();
   if(!state||state.scene?.id!==msg.scene.id||!!state.playerPreview!==!!msg.playerPreview){journal.setContext({campaign:credentials.session,scene:msg.scene.id,role:isGM(msg.you)&&!msg.playerPreview?'gm':'player',preview:!!msg.playerPreview,revision:msg.revision});diag('info','scene.opened',{scene:msg.scene.id,revision:msg.revision,preview:!!msg.playerPreview});}
   if(journal.enabled('trace','scene'))diag('trace','scene.snapshot.received',{scene:msg.scene.id,revision:msg.revision,delivery:msg.delivery,initial:msg.region==null});
   if(!msg.playerPreview&&isGM(msg.you))reconcileTransitions(msg,outbox?.data.queue,journal.enabled('debug')?cmd=>diag('debug','transition.pending_preserved',commandMetadata(cmd)):undefined);
   if(!state||state.scene?.id!==msg.scene.id||!!state.playerPreview!==!!msg.playerPreview){clearActionPresentation();impactGate.clear();areaBursts.clear();}
   if(!state||state.scene?.id!==msg.scene.id||!!state.playerPreview!==!!msg.playerPreview||state.previewRevision!==msg.previewRevision||state.currentFloorId!==msg.currentFloorId){spatialGuide.clear();visionPredictor.clear();visionFollow=null;renderDiagnostics.setPredictionCoverage(null);}
   actionVisualGate.clear(!resetMotion);objectReactionGate.clear();displayUpdateSeq.clear();combatHudUpdateSeq.applied=++combatHudUpdateSeq.received;areaUpdateApplied=++areaUpdateReceived;
   if(objectPresentation.hovered?.startsWith('character:'))objectPresentation.pointer(null,0,0,false);
	  const previousObstacles=obstacleProjectionSocket===socket&&state?.scene.id===msg.scene.id?state.obstacles:null;
   const sameObstacleEdges=previousObstacles?.floorId===msg.obstacles?.floorId&&previousObstacles?.version===msg.obstacles?.version;
   if(sameObstacleEdges&&msg.obstacles)msg.obstacles.edges=previousObstacles?.edges;
   obstacleProjectionSocket=socket;
   msg.areas=areaProjection.accept(msg.areas);
   const draggedFloor=drag?.type==='token'?state?.tokens?.[drag.id]?.floorId:'',priorCatalog=state?.elementCatalog,priorTokenCatalog=state?.tokenCatalog,priorPreviewChoices=state?.scene.id===msg.scene.id?state.previewTokenChoices:null,priorActiveTokenID=confirmedActiveTokenID,priorCatalogVersion=state?._catalogVersion||0,wasPreview=!!state?.playerPreview;const initialRegion=msg.region==null,priorAreaOptions=state?.id===msg.id?state.manualAreaOptions:[],priorObstacleOptions=state?.id===msg.id?state.obstacleOptions:null,priorCombatSettings=state?.id===msg.id?state.combatSettings:null;if(state?.scene.id===msg.scene.id&&wasPreview===!!msg.playerPreview){const id=drag?.type==='token'?drag.id:selected||state.activeTokenId;const before=navigationToken(id),after=msg.tokens?.[id]||msg.tokenCatalog?.[id]||msg.ownedTokens?.[id];if(before&&after)acceptTokenTransition(before,after);}state=msg;if(isEditorView()&&!state.obstacleOptions)state.obstacleOptions=priorObstacleOptions;if(state.playerPreview&&state.vision)state.previewTokenChoices=Array.isArray(msg.previewTokenChoices)?new Map(msg.previewTokenChoices.map(t=>[t.id,t])):priorPreviewChoices||new Map();if(state.combatSettings===undefined&&isEditorView())state.combatSettings=priorCombatSettings;if(isEditorView()&&!Array.isArray(state.manualAreaOptions))state.manualAreaOptions=priorAreaOptions||[];if(isEditorView()&&!state.tokenCatalog)state.tokenCatalog=priorTokenCatalog||{};if(isGM(state.you)&&!state.playerPreview){if(state.elementCatalog)state._catalogVersion=priorCatalogVersion+1;else{state.elementCatalog=priorCatalog||{};state._catalogVersion=priorCatalogVersion;}}else{state.elementCatalog={};state._catalogVersion=0;}if(!initialRegion)regionInFlight=false;desiredSceneID=msg.scene.id;scenes.update(campaign);scenes.showScene(state.scene);retry=0;
   preferredPlayerPreview=!!state.playerPreview;if(wasPreview!==preferredPlayerPreview){hideAreaInspection();mechanicEditor.close(true);actionTargetPicker.close();impactGate.clear();actionImpacts.clear();areaBursts.clear();}if(previewSwitchPending&&previewSwitchPending.enabled===preferredPlayerPreview)previewSwitchPending=null;clearTimeout(previewSwitchTimer);previewSwitchTimer=null;setConnectionStatus('В сети',true);$('sessionTitle').textContent=msg.name;dice.setScene(msg.scene.id,msg.you.id);if(wasPreview!==state.playerPreview||state.playerPreview&&priorActiveTokenID!==(state.activeTokenId||''))actionProgressPanel.setScene('');actionProgressPanel.setScene(msg.scene.id);actionProgressPanel.setManeuver(state.initiative?.maneuver,state.initiative?.preparations,state.initiative?.turnActions);renderInteractionMode();
   const previousFloorID=confirmedFloorID;
   currentFloorID=msg.currentFloorId||orderedFloors(state)[0]?.id||'';
   if(previousFloorID!==currentFloorID&&bestiary.opened)bestiary.floorChanged();
   if(previousFloorID!==currentFloorID){resetMapPan();areaEditor.selected=null;areaEditor.gesture=null;areaEditor.cursor=null;}
   fogOfWar.configure(state);
   mapTools.syncVisionCones();
   confirmedFloorID=currentFloorID;
   obstacleEditor.refresh();areaEditor.sync();refreshEditorHistory();refreshCombatHistory();
   if(drag?.type==='token'&&!sameObstacleEdges)drag.pointerDirty=true;
   if(!sceneCameraInitialized){
    resize();
    initializeSceneCamera(msg,currentFloorID,openingViewport);
    openingViewport=null;
   }else if(!wasPreview&&state.playerPreview&&state.activeTokenId&&msg.entry){
    const view=currentViewRegion();
    if(previousFloorID!==currentFloorID||!regionContains(view,{left:msg.entry.x,top:msg.entry.y,right:msg.entry.x,bottom:msg.entry.y})){
     camera=cameraFromCenter({cx:msg.entry.x,cy:msg.entry.y,scale:camera.scale},viewport);
     scheduleViewportSave();
    }
   }else if(previousFloorID!==currentFloorID)scheduleViewportSave();
	  state.ownedTokens=state.ownedTokens||{};state.tokenListAvatars=state.tokenListAvatars||{};confirmedActiveTokenID=state.activeTokenId||'';pendingActiveSwitch=null;sceneRenderIndex.reset();renderBoundsPaths.syncState(state);renderBoundsResources.syncState(state);rememberActiveToken(state.scene.id,state.activeTokenId||'');resolveCreatedTransition();if(selectedTransition&&!state.transitions?.[selectedTransition])selectedTransition='';if(drag?.type==='token'&&draggedFloor&&state.tokens?.[drag.id]?.floorId!==draggedFloor)drag=null;cancelStaleMovement();refreshMovementSheet();
   if(pendingActiveFocus&&pendingActiveFocus===state.activeTokenId){const token=navigationToken(pendingActiveFocus);if(token){camera.x=token.x-viewport.w/(2*camera.scale);camera.y=token.y-viewport.h/(2*camera.scale);scheduleViewportSave();}pendingActiveFocus='';}
   for(const id of visuals.keys())if(!state.tokens[id])visuals.delete(id);
	  rebuildTokenIndex();
   acceptNPCPlans(msg.npcPlans,received,true);
   delete msg.npcPlans;
   npcManager.sync();
   if((state.playerPreview&&(wasPreview!==state.playerPreview||priorActiveTokenID!==confirmedActiveTokenID))||(isEditorView()&&initialRegion)){
    const active=state.activeTokenId||null;
    if(selected!==active)select(active,false,true);
   }
   if(selected&&!navigationToken(selected))select(null,false,true);else if(selected||state.activeTokenId)syncCharacterWatch();reconcileAssetSelection();renderPanels();
   if(decisionUnitChanged)actionProgressPanel.render();
  if(pendingSheetToken){
   if(!isEditorView()&&selected===state.activeTokenId&&selected===pendingSheetToken&&sheetAvailable(navigationToken(selected),false,state.you.id,state.playerPreview,state.activeTokenId))sceneUI.show('sheet');
   pendingSheetToken='';
  }
  mapTools.syncContext();settingsCenter.refresh('map','access','vision','combat','npc');dirty=true;ensureSceneRegion(currentViewRegion());if(!outbox.inflight)outbox.flush();if(!positionOutbox.inflight)positionOutbox.flush();return;
  }
  if(msg.type==='error'){
   const correction=blockedMoveCorrection(msg,drag,state?.tokens?.[msg.id],state?.scene?.id);
   if(correction){
    if(drag?.input==='keys'&&!drag.combat&&rpgContext&&followCamera&&!rpgView.paused&&correction.drag){
     renderDiagnostics.count('camera_server_correction');
     renderDiagnostics.sample('camera_server_correction_css_px',Math.hypot(correction.drag.x-drag.x,correction.drag.y-drag.y)*camera.scale);
    }
    if(msg.sceneId===state?.scene?.id&&(!msg.floorId||msg.floorId===currentFloorID)){
     if(msg.stateBlocked)rememberRealtimeMovementBlock(state,correction.token);
     if(drag?.id===msg.id){
      showMovementNotice(correction.token,msg.message||'Путь перекрыт',{x:drag.pointerX,y:drag.pointerY});
      if(msg.stateBlocked){correction.drag=null;moveKeys.clear();}
     }
    }
    drag=correction.drag;
    if(correction.token){state.tokens[msg.id]=correction.token;tokenIndex.set(correction.token);movingTokens.add(msg.id);if(msg.stateBlocked)cancelStaleMovement();}
    dirty=true;return;
   }
   if(msg.operation==='view')pendingGeometry=null;
   regionInFlight=false;transitionFollow=null;pendingActiveFocus='';pendingSheetToken='';if(msg.operation==='playerPreview'){preferredPlayerPreview=!!state?.playerPreview;previewSwitchPending=null;clearTimeout(previewSwitchTimer);previewSwitchTimer=null;renderInteractionMode();}if(msg.operation==='activeToken'&&pendingActiveSwitch&&state){state.activeTokenId=pendingActiveSwitch.activeTokenId;state.currentFloorId=pendingActiveSwitch.floorId;currentFloorID=pendingActiveSwitch.floorId;camera=cameraFromCenter(pendingActiveSwitch.center,workspaceSize);scheduleViewportSave();rememberActiveToken(state.scene.id,state.activeTokenId||'');pendingActiveSwitch=null;renderPanels();send({type:'sync'});dirty=true;}diag('warn','protocol.rejected',{preview:!!state?.playerPreview,published:state?.scene?.published,region:!!state?.region,operation:msg.operation,error_code:msg.errorCode,server_reason:msg.diagnosticReason||'unclassified_error',scene:state?.scene?.id});toast(msg.message);if(drag?.type==='pan')endMapPan();drag=null;if(!state&&desiredSceneID){desiredSceneID='';screens.visit(credentials.session,'',true);scenes.showHome();}return;
  }
  if(msg.type==='actionTargets'){if(msg.sceneId===state?.scene.id)actionTargetPicker.updateAdmissions(msg,state.tokens);return;}
  if(msg.type==='actionProgressSync'||msg.type==='actionProgress'){
   const aim=actionTargetPicker.request?.action;
   if(msg.sceneId===state?.scene.id&&actionTargetProgressChanged(aim,msg))actionTargetPicker.close();
   const finishingCheck=!msg.progress&&actionProgressPanel.rows.get(msg.executionId)?.check;
   actionProgressPanel.receive(msg,(id,apply)=>{
    if(finishingCheck)finishedActionPresentation.wait(id).then(ready=>{if(ready)apply();});
    else impactGate.defer(id,apply);
   });return;
  }
  if(msg.type==='activeToken'){
   if(msg.sceneId===state?.scene.id&&isEditorView()){
    state.activeTokenId=confirmedActiveTokenID=msg.activeTokenId||'';
    rememberActiveToken(msg.sceneId,state.activeTokenId);
   }
   return;
  }
  if(msg.type==='previewTokenChoice'){
   if(msg.sceneId===state?.scene.id&&state.previewTokenChoices){
    if(msg.choice)state.previewTokenChoices.set(msg.id,msg.choice);else state.previewTokenChoices.delete(msg.id);
    refreshVisionControls();
   }
   return;
  }
  if(msg.type==='rollHistory'&&msg.sceneId===state?.scene.id&&Number.isSafeInteger(msg.actionGeneration))actionGeneration=msg.actionGeneration;
  if(msg.type==='rollHistory')actionProgressPanel.receive(msg);
  const acceptedTracePage=msg.type==='actionHistoryPage'&&actionTraceJournal.enabled&&msg.sceneId===actionTraceJournal.sceneId&&actionTraceJournal.loading&&msg.beforeActionRevision===actionTraceJournal.requestedCursor;
  actionTraceJournal.handle(msg);
  if(msg.type==='actionTrace'){if(actionTraceJournal.enabled&&msg.event?.sceneId===state?.scene?.id)dice.receiveTraceAction(msg.event);updateJournalHistoryButton();return;}
  if(msg.type==='actionHistoryPage'){if(acceptedTracePage)dice.addOlderActions(msg.actions);updateJournalHistoryButton();return;}
  if(msg.type==='actionTraceHistory'){dice.refreshPresentation();updateJournalHistoryButton();return;}
  if(msg.type==='rollHistory')updateJournalHistoryButton();
  if(msg.type==='visionCones'){
   if(state?.scene?.id===msg.sceneId&&mapTools.showCones&&mapTools.conesAllowed()){
    state.visionCones=updateConeView(state.visionCones,msg.visionCones);dirty=true;
   }
   return;
  }
  if(msg.type==='visionAngle'){
   if(msg.sceneId===state?.scene?.id&&visionProbe?.id===msg.id){visionProbe.angle=msg.angle;dirty=true;}
   return;
  }
  if(msg.type==='actionPresentationReady'){if(state?.scene?.id===msg.sceneId)actionPresentation.ready(msg.executionId);return;}
  if(msg.type==='areaBurst'){
   if(state?.scene?.id===msg.sceneId){const sceneId=msg.sceneId;impactGate.defer(msg.executionId,()=>{if(state?.scene?.id!==sceneId)return;areaBursts.add(msg,performance.now());dirty=true;});if(!msg.hasRoll&&!msg.hasMessage)impactGate.present(msg.executionId);}return;
  }
  if(msg.type==='maneuverStops'){return;} // authoritative prefix already received as token movement
  if(msg.type==='actionImpact'||msg.type==='actionImpactBatch'){
   if(state?.scene?.id===msg.sceneId){
    const sceneId=msg.sceneId,targets=msg.type==='actionImpactBatch'?(msg.targets||[]):[msg],unannounced=!msg.hasRoll&&!msg.hasMessage,generation=actionPresentation.generation;
    const addImpacts=(now,hitAt,contact)=>{
     if(msg.failedAttack&&actionImpacts.addFailure(msg.executionId,msg.failedAttack,now,hitAt))dirty=true;
     if(msg.projectile&&(!msg.movement||!unannounced)){
      if(actionImpacts.addProjectile(msg.executionId,msg.projectile,now,hitAt))dirty=true;
      hitAt=Math.max(hitAt??now,now+actionImpacts.timeUntilHit(msg.executionId,now));
     }
     const hitTokenId=msg.projectile?.miss?undefined:msg.projectile?.targetTokenId;
     if(actionImpacts.addBatch(targets.map(target=>({...target,executionId:msg.executionId,hitAt,contact,hitTokenId})),state.tokens,now))dirty=true;
    };
    const timing=msg.movement,move=timing&&state.tokens?.[timing.tokenId]?.floorId===timing.floorId?confirmedCombatMoves.get(timing.tokenId):null;
    const receivedAt=performance.now(),hitAt=move?movementImpactTime(timing,move,receivedAt):undefined;
    if(timing&&unannounced){
     const pose=timing.stream?visuals.get(timing.tokenId):null;
     let notBefore;
     if(msg.projectile){
      actionImpacts.addProjectile(msg.executionId,msg.projectile,receivedAt,hitAt);
      notBefore=receivedAt+actionImpacts.timeUntilHit(msg.executionId,receivedAt);
     }
     actionVisualGate.atMovement(msg.executionId,timing,pose?.remotePositions,timing.stream?null:move,
      (now,contact)=>addImpacts(now,now,contact),{own:pose?.ownSegment,notBefore});
     dirty=true;return;
    }
    if(unannounced)actionVisualGate.hold(msg.executionId);
    impactGate.defer(msg.executionId,exchange=>{
     if(state?.scene?.id!==sceneId||generation!==actionPresentation.generation)return;
     const now=exchange?.start??performance.now();
     addImpacts(now,!exchange&&hitAt>now?hitAt:undefined);
     if(unannounced){const flight=actionImpacts.timeUntilHit(msg.executionId,now);actionPresentation.delay(flight).then(ok=>{if(ok&&generation===actionPresentation.generation&&state?.scene?.id===sceneId)actionVisualGate.presentNow(msg.executionId);});}
    });
    if(unannounced)impactGate.present(msg.executionId);
   }
   return;
  }
  if(dice.handle(msg))return;
  if(!state)return;
  if(msg.sceneId!==state.scene.id)return;
  if(msg.type==='fogPatch'){
   const start=performance.now();
   if(fogOfWar.accept(msg,state,start)){
    dirty=true;
    if(fogOfWar.patches===1||journal.enabled('debug','map'))diag(fogOfWar.patches===1?'info':'debug','map.fog_patch',{...fogOfWar.diagnostics(state,start),count:msg.tiles.length});
   }
   renderDiagnostics.sample('fog_apply_ms',performance.now()-start);
   renderDiagnostics.sample('fog_tiles',msg.tiles?.length);
   return;
  }
  if(!Number.isSafeInteger(msg.delivery)){diag('warn','sync.delivery_missing',{scene:state.scene.id});send({type:'sync'});return;}
   if(msg.delivery<=state.delivery)return;
   if(msg.delivery!==state.delivery+1){diag('warn','sync.delivery_gap',{scene:state.scene.id,delivery:msg.delivery,expected:state.delivery+1});send({type:'sync'});return;}
   if(msg.type==='npcAdmin'||msg.type==='npcPlans'){
    state.delivery=msg.delivery;state.revision=Math.max(state.revision,msg.revision);
    if(msg.npcAdmin&&isEditorView()){
     const started=performance.now();
     state.npcAdmin=mergeNPCAdmin(state.npcAdmin,msg.npcAdmin);npcManager.update(msg.npcAdmin);
     if(msg.npcAdmin.config)settingsCenter.refresh('npc');
     renderDiagnostics.sample('npc_admin_cpu_ms',performance.now()-started);
    }
    if(msg.npcPlans){
     const started=performance.now();acceptNPCPlans(msg.npcPlans,received);
     renderDiagnostics.sample('npc_plans_cpu_ms',performance.now()-started);
    }
    return;
   }
   if(msg.type==='maneuverSight'){
    state.delivery=msg.delivery;state.revision=Math.max(state.revision,msg.revision);
    acceptManeuverSight(msg);return;
   }
   if(msg.type==='regionPatch'){
    if(msg.currentFloorId!==state.currentFloorId||!msg.region){regionInFlight=false;send({type:'sync'});return;}
    const started=performance.now();state.region=msg.region;applyVisionPatch(msg,dispatchedAt);visionMemory.accept(msg.memory);
    acceptNPCPlans(msg.npcPlans,received,true);
    if(!pendingActiveSwitch&&!previewSwitchPending)regionInFlight=false;
    renderDiagnostics.regionPatch(msg,received,performance.now()-started);
    ensureSceneRegion(currentViewRegion());return;
   }
   if(msg.type==='visionPatch'){const started=performance.now(),priorVision=state.vision;applyVisionPatch(msg,dispatchedAt);acceptManeuverSight(msg,priorVision);renderDiagnostics.projection(msg,received,performance.now()-started,state.vision);return;}
   if(msg.type.startsWith('element')){
    const old=state.elements?.[msg.id];let next=msg.element;if(msg.asset?.id)state.assets[msg.asset.id]=msg.asset;if(msg.type==='elementTransform'){if(!old){diag('warn','sync.element_transform_missing',{scene:state.scene.id,element:msg.id,revision:msg.revision,reason:'missing_baseline'});send({type:'sync'});return;}next={...old,transform:msg.transform};}
    state.revision=msg.revision;state.delivery=msg.delivery;
    if(msg.catalogDeleted&&selectedAssets.has(msg.id)){selectedAssets.delete(msg.id);if(selectedElement===msg.id)selectedElement=[...selectedAssets].at(-1)||null;}if(msg.catalogElement){state.elementCatalog[msg.catalogElement.id]=msg.catalogElement;state._catalogVersion=(state._catalogVersion||0)+1;}else if(msg.catalogDeleted){delete state.elementCatalog[msg.id];state._catalogVersion=(state._catalogVersion||0)+1;if(selectedElement===msg.id)selectElement(null);}
    if(msg.type==='elementDelete'){entityReveals.remove('elements',msg.id);delete state.elements[msg.id];sceneRenderIndex.elementChanged(old,null);if(!state.elementCatalog?.[msg.id]&&selectedElement===msg.id)selectElement(null);if(old?.assetId)pruneAssetMetadata(old.assetId);}else if(msg.type==='elementUpsert'&&next){if(!old&&msg.revealed&&visionVisual.entityFade&&!isEditorView())entityReveals.start('elements',next.id,performance.now());state.elements[next.id]=next;sceneRenderIndex.elementChanged(old,next);if(old?.assetId&&old.assetId!==next.assetId)pruneAssetMetadata(old.assetId);if(hoveredObject===next.id)objectPresentation.hideHover();}else if(msg.type==='elementTransform'&&next){state.elements[next.id]=next;sceneRenderIndex.elementChanged(old,next);}
    if(msg.type!=='elementTransform'){reconcileAssetSelection();renderPanels();}else if(selectedElement===msg.id)fillElementProperties();dirty=true;return;
   }
   const old=state.tokens[msg.id];let next=msg.token,passageChanged=false;if(state.vision&&Number.isFinite(msg.visionAngle)){state.vision.angles??={};state.vision.angles[msg.id]=msg.visionAngle;}if(msg.asset?.id)state.assets[msg.asset.id]=msg.asset;if(msg.characterDisplay?.id){
    const cid=msg.characterDisplay.id;state.characterDisplays??={};
    passageChanged=state.tokens[drag?.id]?.characterInstanceId===cid&&!!state.characterDisplays[cid]?.movementPassage!==!!msg.characterDisplay.movementPassage;
    const moving=old?.characterInstanceId===cid&&(msg.motion||msg.combatMoveToken===msg.id);
    if(!moving)displayUpdateSeq.delete(cid);
    state.characterDisplays[cid]=moving?movementDisplay(state.characterDisplays[cid],msg.characterDisplay):msg.characterDisplay;
   }
  if(msg.type==='move'){
   if(!old){send({type:'sync'});return;}
   next={...old,x:msg.x,y:msg.y,...(Number.isFinite(msg.lookAngle)?{lookAngle:msg.lookAngle}:{})};
  }
   const propertiesChanged=!old||!next||old.name!==next.name||old.size!==next.size||old.rotation!==next.rotation||old.floorId!==next.floorId||old.color!==next.color||old.opacity!==next.opacity||!sameValue(old.ownerIds,next.ownerIds)||old.hidden!==next.hidden||old.asset!==next.asset||old.appearance!==next.appearance&&!sameValue(old.appearance,next.appearance),characterLinkChanged=old?.characterInstanceId!==next?.characterInstanceId;
  state.revision=msg.revision;
  state.delivery=msg.delivery;
  if(msg.visionCones&&mapTools.showCones)state.visionCones=updateConeView(state.visionCones,msg.visionCones);
  if(msg.type==='upsert'&&isEditorView())acceptTokenTransition(old||state.tokenCatalog?.[msg.id],next);
	  if(drag?.type==='token'&&msg.id===drag.id&&msg.type==='upsert'&&old&&(next?.floorId!==old.floorId||next?.transitionRevision!==old.transitionRevision))drag=null;
	  if((msg.type==='delete'||characterLinkChanged||next?.hidden&&!isEditorView()||old?.floorId!==next?.floorId)&&objectPresentation.hovered===`character:${msg.id}`){objectPresentation.pointer(null,0,0,false);}
  if(msg.type==='delete'){
   entityReveals.remove('tokens',msg.id);confirmedCombatMoves.delete(msg.id);actionImpacts.removeToken(msg.id);delete state.tokens[msg.id];visuals.delete(msg.id);tokenIndex.remove(msg.id);movingTokens.delete(msg.id);const listed=state.ownedTokens?.[msg.id]||state.tokenCatalog?.[msg.id];if(listed)updateTokenRow(listed);else removeTokenRow(msg.id);
	if(old?.characterInstanceId&&!Object.values(state.tokens).some(token=>token.characterInstanceId===old.characterInstanceId)){displayUpdateSeq.delete(old.characterInstanceId);delete state.characterDisplays?.[old.characterInstanceId];}
   }else if(next){
    acceptRemoteTokenPosition(old,next,msg.motion,dispatchedAt);
    if(!old&&msg.revealed&&visionVisual.entityFade&&!isEditorView())entityReveals.start('tokens',msg.id,performance.now());acceptCombatAnimation(msg,old,next);state.tokens[msg.id]=next;tokenIndex.set(next);if(!old||old.x!==next.x||old.y!==next.y||old.lookAngle!==next.lookAngle)movingTokens.add(msg.id);if(usesPlayerInteraction()){const listed=state.ownedTokens[msg.id];if(listed)updateTokenRow(listed);else removeTokenRow(msg.id);}else{state.tokenCatalog=state.tokenCatalog||{};state.tokenCatalog[msg.id]=next;if(propertiesChanged)renderTokenList();else updateTokenRow(next);}
  }
  $('revision').textContent=`Ревизия ${state.revision}`;
  if(propertiesChanged&&isEditorView()){refreshVisionControls();npcManager.sync();}
  if(propertiesChanged&&state.initiative?.entries?.length)mapTools.combatTracker.refresh();
  if(propertiesChanged&&selected===msg.id)fillProperties();
  if(characterLinkChanged&&selected===msg.id){syncCharacterWatch();renderCharacterPanel();}
  if(old?.asset&&old.asset!==next?.asset)pruneAssetMetadata(old.asset);
  acceptManeuverSight(msg);
  if(!next||propertiesChanged||msg.characterDisplay)cancelStaleMovement(passageChanged);
  if(selected&&!navigationToken(selected))select(null);
  dirty=true;
 };
 socket.onclose=event=>{
  if(socket!==connection)return;
  if(npcManager.report.active)npcManager.report.event('WebSocket закрыт · код '+event.code);
  pendingGeometry=null;wallEditorScene='';
  if(sceneUI?.current==='obstacles')sceneUI.close();
  else obstacleEditor.deactivate();
  npcRecording.disconnected();
  npcPlayback.clear();npcPlayback.clock.reset();positionOutbox.inflight=false;discardMovement(()=>true);resetTokenControls();visuals.clear();movingTokens.clear();maneuverSight.clear();visionMemory.clear();renderDiagnostics.disconnected(incoming,event.code);confirmedCombatMoves.clear();entityReveals.clear();visionMask.polish.invalidate();visionPredictor.clear();visionFollow=null;resetMapPan();mapTools.reset();clearTimeout(campaignSnapshotTimer);saveViewportNow();scenes.setConnected(false);diag(stopped?'info':'warn','websocket.closed',{code:event.code,attempt:retry});closeBestiary();closeObjectPresets();objectPresetEditor.reset();mediaLibrary.closeAll();mechanicEditor.close(true);objectPointer=null;hideAreaInspection();objectPresentation.reset();characterArtwork.reset();actionGeneration=null;actionTargetPicker.close();actionProgressPanel.setScene('');clearTimeout(commandTimer);clearTimeout(positionCommandTimer);abortUploads();characterWatch.disconnect();clearActionPresentation();dice.disconnect();if(stopped)return;outbox.inflight=false;positionOutbox.inflight=false;if(drag?.combat)endDrag(false);else if(drag?.type==='token'||drag?.type==='element'||drag?.type==='vision')endDrag();drag=null;dirty=true;setConnectionStatus('Нет связи · повтор…',false);reconnectTimer=setTimeout(connect,Math.min(1000*2**retry++,10000));};
 socket.onerror=()=>{if(socket!==connection)return;diag('warn','websocket.error');connection.close();};
}
$('sceneExit').onclick=goCampaignHome;
function leaveCampaign(){
 if(!canLeaveScreen(leaveCampaign))return;
 screens.visit();
 restoreScreen(screens.current);
}
$('leaveCampaign').onclick=leaveCampaign;
document.querySelector('.table-header .brand').onclick=event=>{
 if(event.ctrlKey||event.metaKey||event.shiftKey||event.altKey||event.button!==0)return;
 event.preventDefault();leaveCampaign();
};
function acceptCombatAnimation(msg,old,next){
 if(!next)return;
 if(old&&(next.floorId!==old.floorId||next.transitionRevision!==old.transitionRevision||next.characterInstanceId!==old.characterInstanceId)){
  visuals.delete(next.id);confirmedCombatMoves.delete(next.id);actionImpacts.removeToken(next.id);return;
 }
 if(!old||old.floorId!==next.floorId){confirmedCombatMoves.delete(next.id);return;}
 if(old.x===next.x&&old.y===next.y&&(old.lookAngle||0)===(next.lookAngle||0))return;
 confirmedCombatMoves.delete(next.id);
 if(msg.combatMoveToken!==next.id||next.floorId!==currentFloorID)return;
 const duration=visionVisual.combatMoveMs;
 if(controlledToken()?.id===next.id){aimSession=null;controlCursor=null;}
 if(duration>0){const from=old;confirmedCombatMoves.set(next.id,startConfirmedCombatMove(from,next,performance.now(),duration));movingTokens.add(next.id);visuals.set(next.id,{x:from.x,y:from.y});renderDiagnostics.count('combat_move_animation_started');}
 else visuals.set(next.id,{x:next.x,y:next.y});
}
function safeCorrection(v,t){
 const distance=Math.hypot(v.x-t.x,v.y-t.y);
 renderDiagnostics.sample('motion_correction_px',distance*camera.scale);
 return distance<=t.size&&distance*camera.scale<=96&&!tokenMovementError(state,t)&&canMoveTokenSegment(state,t.floorId,v,t);
}
function motionVersionChanged(before,after){
 return !!before?.inCombat!==!!after?.inCombat||(before?.realtimeMoveEpoch||0)!==(after?.realtimeMoveEpoch||0);
}
function resetPlayback(){
 visionMemory.finish();
 maneuverSight.clear();
 npcPlayback.clear();
 visuals.clear();movingTokens.clear();confirmedCombatMoves.clear();resetTokenControls();
 for(const id of actionVisualGate.movement.keys())actionVisualGate.finishMovement(id);
}
function acceptRemoteTokenPosition(old,next,stamp,received,initiative=state.initiative){
 if(!old)return;
 let visual=visuals.get(next.id);
 const changed=old.x!==next.x||old.y!==next.y||old.lookAngle!==next.lookAngle;
 if(visual&&stamp?.own&&changed&&old.floorId===next.floorId&&old.transitionRevision===next.transitionRevision){
  // An echo never delays local input. Retain one segment for a following
  // contact message, since the user's cursor may already be much farther.
  visual.ownSegment={stream:stamp.stream,index:stamp.index,x:old.x,y:old.y,dx:next.x-old.x,dy:next.y-old.y};
 }
 if(initiative?.inCombat||stamp?.own||drag?.id===next.id||old.floorId!==next.floorId||old.transitionRevision!==next.transitionRevision||
    old.characterInstanceId!==next.characterInstanceId||!sameValue(old.ownerIds,next.ownerIds)){
  if(visual)delete visual.remotePositions;
  return;
 }
 if(!stamp){
  if(changed&&visual)delete visual.remotePositions;
  return;
 }
 if(!visual&&changed){
  visual={x:old.x,y:old.y,heading:old.lookAngle,floorId:old.floorId,transitionRevision:old.transitionRevision};
  visuals.set(next.id,visual);
 }
 if(!visual)return;
 if(changed||visual.remotePositions){
  const before=visual.remotePositions,step=before?.stream===stamp.stream?stamp.time-before.sourceTime:undefined;
  const starved=before?.starved,index=before?.index;
  queueRemoteTokenPosition(visual,next,stamp,received);
  const track=visual.remotePositions;
  if(track&&(before!==track||index!==track.index)){
   renderDiagnostics.motion(track,step,received);
   if(starved&&before===track&&step>0)renderDiagnostics.count('motion_starved');
  }
 }
}
function applyVisionPatch(msg,received){
 const regionUpdate=msg.type==='regionPatch',metric=regionUpdate?'region':'fov';
 const priorVision=state.vision,priorAreas=state.areas||[],priorInitiative=state.initiative,priorSelected=selected,priorSelectedToken=navigationToken(selected);
 if(msg.actionDoors)state.actionDoors=msg.actionDoors;
 if(msg.actionHints)state.actionHints=msg.actionHints;
 acceptMovementGuides(msg);
 state.vision=updateVisionView(state.vision,msg.vision);
 if(msg.visionCones&&mapTools.showCones)state.visionCones=updateConeView(state.visionCones,msg.visionCones);
 if(priorVision?.fog?.id!==state.vision?.fog?.id||priorVision?.previewFogDisabled!==state.vision?.previewFogDisabled){
  fogOfWar.configure(state);refreshPreviewFog();
 }
 state.delivery=msg.delivery;state.revision=msg.revision;if(!regionUpdate)visionProbe=null;
 state.areas=areaProjection.accept(msg.areas);areaUpdateApplied=++areaUpdateReceived;state.initiative=msg.initiative||state.initiative;actionProgressPanel.setManeuver(state.initiative?.maneuver,state.initiative?.preparations,state.initiative?.turnActions);if(actionTargetPicker.request?.preparation&&actionTargetPicker.request.preparation.turnId!==state.initiative?.turnId)actionTargetPicker.close();
 Object.assign(state.assets,msg.assets);
 state.characterDisplays??={};
 for(const [id,t] of Object.entries(msg.tokens||{})){
  if(!msg.motions?.[id]&&msg.combatMoveToken!==id)continue;
  const cid=t.characterInstanceId;
  if(state.tokens[id]?.characterInstanceId===cid&&msg.characterDisplays?.[cid]){
   msg.characterDisplays[cid]=movementDisplay(state.characterDisplays[cid],msg.characterDisplays[cid]);
  }
 }
 Object.assign(state.characterDisplays,msg.characterDisplays);
 if(priorInitiative?.inCombat!==state.initiative?.inCombat)sceneUI.updateIndicators(state.initiative?.inCombat);
   if(motionVersionChanged(priorInitiative,state.initiative))resetPlayback();
 const assets=new Set(),departing=new Set();
 const oldContext=visionPresentationContext(priorVision),nextContext=visionPresentationContext(state.vision);
 if(oldContext!==nextContext){maneuverSight.clear();visionMemory.finish();entityReveals.clear();visionMask.polish.invalidate();}
 if(!regionUpdate&&oldContext===nextContext&&visionVisual.entityFade&&!isEditorView()){
  const now=performance.now();
  for(const id of msg.revealedTokens||[])if(!state.tokens[id]&&msg.tokens?.[id])entityReveals.start('tokens',id,now);
  for(const id of msg.revealedElements||[])if(!state.elements[id]&&msg.elements?.[id])entityReveals.start('elements',id,now);
 }
 for(const id of msg.removedTokens||[]){
  entityReveals.remove('tokens',id);confirmedCombatMoves.delete(id);actionImpacts.removeToken(id);
  const t=state.tokens[id];if(t?.characterInstanceId)departing.add(t.characterInstanceId);if(t?.asset)assets.add(t.asset);
  delete state.tokens[id];tokenIndex.remove(id);visuals.delete(id);movingTokens.delete(id);
  if(drag?.id===id){drag=null;moveKeys.clear();}
  if(objectPresentation.hovered===`character:${id}`)objectPresentation.pointer(null,0,0,false);
 }
 for(const id of msg.removedElements||[]){
  entityReveals.remove('elements',id);const previous=state.elements[id];delete state.elements[id];sceneRenderIndex.elementChanged(previous,null);
  if(previous?.assetId)assets.add(previous.assetId);
  if(hoveredObject===id){hoveredObject=null;objectPresentation.pointer(null,0,0,false);}
 }
 for(const [id,t] of Object.entries(msg.tokens||{})){
  const previous=state.tokens[id];acceptRemoteTokenPosition(previous,t,msg.motions?.[id],received);acceptCombatAnimation(msg,previous,t);state.tokens[id]=t;tokenIndex.set(t);
  if(!previous||previous.x!==t.x||previous.y!==t.y||previous.lookAngle!==t.lookAngle)movingTokens.add(id);
 }
 for(const [id,e] of Object.entries(msg.elements||{})){
  const previous=state.elements[id];state.elements[id]=e;sceneRenderIndex.elementChanged(previous,e);
 }
 if(departing.size){for(const t of Object.values(state.tokens))departing.delete(t.characterInstanceId);for(const id of departing){delete state.characterDisplays[id];displayUpdateSeq.delete(id);}}
 // One pass over retained entities rather than a full scan per evicted asset.
 if(assets.size){for(const t of Object.values(state.tokens))assets.delete(t.asset);for(const e of Object.values(state.elements))assets.delete(e.assetId);for(const asset of assets)delete state.assets[asset];}
 if(selected&&!navigationToken(selected))select(null);
 if(regionUpdate){
  if(!isEditorView())$('emptyMap').hidden=Object.keys(state.elements).length>0;
  if(selected&&(msg.tokens?.[selected]||msg.removedTokens?.includes(selected)))fillProperties();
  if(selectedElement&&(msg.elements?.[selectedElement]||msg.removedElements?.includes(selectedElement)))fillElementProperties();
  $('revision').textContent=`Ревизия ${state.revision}`;
 }
 if(actionTargetPicker.request){targetHover=null;if(actionTargetPicker.request.preparation)actionTargetPicker.updatePreparation(null);objectPresentation.hideHover();}
 hideAreaInspection();
 if(state.vision?.hideOutsideVision&&objectPresentation.hovered)refreshPresentationPointer(objectPresentation.alt);
 if(motionVersionChanged(priorInitiative,state.initiative)||msg.removedTokens?.length||
    drag?.type==='token'&&msg.tokens?.[drag.id]||positionOutbox?.data.queue.length||renderDiagnostics.outgoing?.queue.length)cancelStaleMovement(false);
 // The projection carries initiative and areas on every FOV update, including
 // geometry-only updates. Do not refresh unrelated DOM on that hot path.
 const uiStarted=performance.now();
 if(actionCardsChanged(priorInitiative,state.initiative))renderCharacterPanel();
 const rosterChanged=visionUIChanged(priorVision,state.vision)||priorSelected!==selected;
 const selectedToken=navigationToken(selected);
 const toolsChanged=priorSelected!==selected||priorSelectedToken?.size!==selectedToken?.size||!!priorSelectedToken!==!!selectedToken||
  visionInitiativeUIChanged(priorInitiative,state.initiative)||
  (isEditorView()&&visionAreaUIChanged(priorAreas,state.areas));
 if(rosterChanged){refreshVisionControls();renderDiagnostics.count(metric+'_roster_refresh');}else renderDiagnostics.count(metric+'_roster_skipped');
 if(toolsChanged){mapTools.refreshUI();renderDiagnostics.count(metric+'_tools_refresh');}else renderDiagnostics.count(metric+'_tools_skipped');
 // The movement sheet is updated by the character watch / unit-change handlers.
 renderDiagnostics.sample(metric+'_ui_cpu_ms',performance.now()-uiStarted);dirty=true;
}
function refreshVisionControls(){visionControls?.refresh(state,isEditorView(),selected,currentFloorID);workspaceMenus?.syncActor();}
function sendVisionMode(mode){if(state?.vision&&!previewSwitchPending)send({type:'visionMode',sceneId:state.scene.id,visionMode:mode});}
function canMove(t){return !!state&&!campaign?.simulation?.paused&&!previewSwitchPending&&(isEditorView()||!t.hidden&&(state.playerPreview?t.id===state.activeTokenId&&!pendingActiveSwitch:t.ownerIds?.includes(state.you.id)));}
function navigationToken(id){const token=state?.tokens?.[id]||state?.tokenCatalog?.[id]||state?.ownedTokens?.[id];return token&&id===confirmedActiveTokenID&&id===state?.activeTokenId&&state?.activeCharacterId&&!token.characterInstanceId?{...token,characterInstanceId:state.activeCharacterId}:token;}
function actorCommandPending(command){return ['actionExecute','combatMove','maneuverAnswer','prepareReaction','cancelReaction','initiativeUpdate','roll','visionDirection'].includes(command.type);}
let pendingSheetToken='';
function choosePreviewToken(id,focus){
 if(!state?.playerPreview||previewSwitchPending||pendingActiveSwitch)return false;
 if(id===state.activeTokenId&&!focus){if(id)select(id);return true;}
 if(id&&!navigationToken(id)&&!state.previewTokenChoices?.has(id))return false;
 if(drag||positionOutbox?.data.queue.length||outbox?.data.queue.some(actorCommandPending)){toast('Дождитесь подтверждения предыдущей команды');return false;}
 const region=boundedRegion(currentViewRegion());
 if(!send({type:'activeToken',sceneId:state.scene.id,activeTokenId:id,focus,region,previewRevision:state.previewRevision||0}))return false;
 pendingActiveSwitch={activeTokenId:state.activeTokenId,floorId:currentFloorID,center:cameraCenter(camera,workspaceSize)};
 pendingSheetToken=id||'';
 pendingActiveFocus=focus?id:'';
 regionInFlight=true;
 actionTargetPicker.close();
 return true;
}
function activatePlayerToken(token,focus){
 if(state?.playerPreview)return !!token&&choosePreviewToken(token.id,focus);
 if(!token||!usesPlayerInteraction()||(!isGM(state.you)&&(token.hidden||!token.ownerIds?.includes(state.you.id))))return false;
 if(token.id!==selected&&!confirmLeaveEdit(()=>activatePlayerToken(navigationToken(token.id),focus)))return false;
 if(!needsActiveTokenRequest(token,focus,confirmedActiveTokenID,confirmedFloorID,pendingActiveSwitch)){select(token.id);dirty=true;return true;}
 const targetView=focus?{left:token.x-viewport.w/(2*camera.scale),top:token.y-viewport.h/(2*camera.scale),right:token.x+viewport.w/(2*camera.scale),bottom:token.y+viewport.h/(2*camera.scale)}:currentViewRegion();const region=boundedRegion(targetView),previous={activeTokenId:confirmedActiveTokenID,floorId:confirmedFloorID||currentFloorID,center:cameraCenter(camera,workspaceSize)};
 if(!send({type:'activeToken',sceneId:state.scene.id,activeTokenId:token.id,focus,region,previewRevision:state.previewRevision||0}))return false;
 regionInFlight=true;pendingActiveSwitch=previous;pendingSheetToken=token.id;
 if(focus){pendingActiveFocus=token.id;camera.x=token.x-viewport.w/(2*camera.scale);camera.y=token.y-viewport.h/(2*camera.scale);scheduleViewportSave();}
 state.activeTokenId=token.id;state.currentFloorId=token.floorId;currentFloorID=token.floorId;rememberActiveToken(state.scene.id,token.id);select(token.id);
 renderPanels();dirty=true;return true;
}
function abortUploads(){for(const controller of uploadControllers)controller.abort();uploadControllers.clear();}
function clearSceneState(preserveCharacterWatch=false){
 workspaceMenus?.reset();sceneUI?.reset();pendingSheetToken='';
 tokenEmotes.clear();stopEmoteSound();
 cursorCoordinates.clear();
 if(npcManager.opened)npcManager.close();
 npcPlayback.clear();
 if(state)discardMovement(c=>c.sceneId===state.scene.id);
 spatialGuide.clear();
 resetTokenControls();
 maneuverSight.clear();visionMemory.clear();fogOfWar.clear();renderDiagnostics.sceneCleared();confirmedCombatMoves.clear();entityReveals.clear();visionPredictor.clear();visionMask.clear();visionFollow=null;
 visionControls?.refresh(null,false,'','');visionHoverID='';visionProbe=null;
 obstacleEditor.reset();
 resetMapPan();
 actionProgressPanel.setScene('');
 closeBestiary();bestiary.explorer.characters.invalidate();
 closeObjectPresets();objectPresetEditor.reset();lastBestiarySheet=null;directSheetID='';closePresetSheetNow();
 mapTools.reset();
 openingViewport=null;
 assetClipboard=null;selectedAssets.clear();setAssetAreaTool(false);
 mediaLibrary.closeAll();mechanicEditor.close(true);mediaLayersByFloor.clear();mediaLayerScene='';
 objectEditor.reset();objectPresentation.reset();characterArtwork.reset();objectMasks.clear();assignmentMasks.clear();clearPresetDrop();objectPointer=null;hideAreaInspection();
 actionTraceJournal.setContext('',false);clearActionPresentation();actionVisualGate.clear();objectReactionGate.clear();impactGate.clear();actionImpacts.clear();areaBursts.clear();displayUpdateSeq.clear();combatHudUpdateSeq.applied=++combatHudUpdateSeq.received;actionGeneration=null;actionTargetPicker.close();closeTokenContextMenu();closeTokenCreatePanel();saveViewportNow();clearTimeout(viewportSaveTimer);clearTimeout(tokenAutosaveTimer);clearTimeout(elementAutosaveTimer);clearTimeout(transitionNameTimer);clearTimeout(previewSwitchTimer);viewportSaveTimer=null;tokenAutosaveTimer=null;elementAutosaveTimer=null;transitionNameTimer=null;transitionPropertyDrafts.clear();previewSwitchTimer=null;previewSwitchPending=null;viewportSaveDirty=false;abortUploads();dice.setScene('');if(preserveCharacterWatch){const previous=selected;selected=null;if(previous&&tokenRows.has(previous))tokenRows.get(previous).classList.remove('selected');fillProperties();}else{select(null);discardCharacterPanelDisplay();}selectElement(null);selectedTransition='';transitionDraft=null;transitionCursor=null;walkableTool='';renderBoundsTool='';areaEditor.setTool('','');drag=null;state=null;refreshCombatHistory();if(!preserveCharacterWatch)characterWatch.unwatch();currentFloorID='';pendingActiveFocus='';confirmedActiveTokenID='';confirmedFloorID='';pendingActiveSwitch=null;regionInFlight=false;regionZoomScale=null;regionLastZoomAt=-Infinity;regionShrinkAt=Infinity;sceneCameraInitialized=false;tokenIndex.clear();sceneRenderIndex.clear();renderBoundsPaths.clear();boundaryFeather.clear();renderBoundsResources.clear();visuals.clear();movingTokens.clear();for(const id of [...tokenRows.keys()])removeTokenRow(id);wanted.clear();imagePlans.clear();for(const controller of pending.values())controller.abort();$('emptyMap').hidden=false;renderInteractionMode();dirty=true;}
function rebuildTokenIndex(){tokenIndex.clear();movingTokens.clear();for(const t of Object.values(state.tokens)){tokenIndex.set(t);const v=visuals.get(t.id);if(v&&(v.x!==t.x||v.y!==t.y||v.remotePositions?.samples.length>1||confirmedCombatMoves.has(t.id)))movingTokens.add(t.id);}}
function renderMembers(){
 $('members').replaceChildren();let online=0;
 const gmCount=Object.values(state.members).filter(isGM).length;
  for(const m of Object.values(state.members)){if(m.revoked)continue;const row=document.createElement('div');row.className='member';const dot=document.createElement('span');dot.className='live-dot'+(state.online[m.id]?'':' offline');const name=document.createElement('span');name.textContent=m.name;const role=document.createElement('small');role.textContent=isGM(m)?'ведущий':'игрок';row.append(dot,name,role);if(isEditorView()){const toggle=document.createElement('button');toggle.type='button';toggle.className='member-role-toggle';toggle.textContent=isGM(m)?'Снять GM':'Сделать GM';toggle.title=isGM(m)?'Убрать права ведущего':'Дать права ведущего';toggle.disabled=isGM(m)&&gmCount<=1;toggle.onclick=()=>queueCommand('memberUpdate',{memberId:m.id,gm:!isGM(m)});row.append(toggle);}$('members').append(row);if(state.online[m.id])online++;}
 $('memberCount').textContent=online;
}
function resourceOverlayState(){return state||campaign||{};}
// Keep the floor switcher inside the map; position is a local client preference.
function installFloorSwitcherDrag(){
 const panel=$('floorButtons').parentElement,handle=panel.querySelector('.scene-label-heading'),stage=$('stage'),key='atlas-floor-switcher-position-v1';let position=null,move=null;
 try{const saved=JSON.parse(localStorage.getItem(key));if(Number.isFinite(saved?.x)&&Number.isFinite(saved?.y))position=saved;}catch{}
 const clamp=(n,max)=>Math.max(0,Math.min(max,n));
 const place=()=>{if(!position)return;const w=Math.max(0,stage.clientWidth-panel.offsetWidth),h=Math.max(0,stage.clientHeight-panel.offsetHeight);panel.style.left=`${Math.round(clamp(position.x,1)*w)}px`;panel.style.top=`${Math.round(clamp(position.y,1)*h)}px`;};
 handle.title='Перетащить переключатель этажей';handle.addEventListener('pointerdown',e=>{if(e.button!==0)return;const bounds=panel.getBoundingClientRect();move={id:e.pointerId,x:e.clientX-bounds.left,y:e.clientY-bounds.top};handle.setPointerCapture(e.pointerId);e.preventDefault();});
 handle.addEventListener('pointermove',e=>{if(move?.id!==e.pointerId)return;const rect=stage.getBoundingClientRect(),w=Math.max(0,stage.clientWidth-panel.offsetWidth),h=Math.max(0,stage.clientHeight-panel.offsetHeight);position={x:w?clamp(e.clientX-rect.left-move.x,w)/w:0,y:h?clamp(e.clientY-rect.top-move.y,h)/h:0};place();});
 const finish=e=>{if(move?.id!==e.pointerId)return;move=null;if(position)try{localStorage.setItem(key,JSON.stringify(position));}catch{}};
 handle.addEventListener('pointerup',finish);handle.addEventListener('pointercancel',finish);handle.addEventListener('lostpointercapture',finish);new ResizeObserver(place).observe(stage);new ResizeObserver(place).observe(panel);place();
}
installFloorSwitcherDrag();
let floorDragID='',floorButtonsKey='';
function renderSceneLocation(){const floor=state?.floors?.[currentFloorID];$('sceneLabel').textContent=floor?.name||'Этажи';const floors=orderedFloors(state).reverse(),buttons=$('floorButtons'),key=JSON.stringify([state?.scene?.id,currentFloorID,isEditorView(),floors.map(f=>[f.id,f.name,f.order])]);if(key===floorButtonsKey)return;floorButtonsKey=key;buttons.replaceChildren();if(!isEditorView()||floors.length<2){buttons.hidden=true;return;}buttons.hidden=false;for(const item of floors){const button=document.createElement('button');button.type='button';button.textContent=item.name;button.className=item.id===currentFloorID?'active':'';button.setAttribute('aria-pressed',String(item.id===currentFloorID));button.title='Открыть этаж «'+item.name+'». Перетащите для изменения порядка.';button.draggable=true;button.ondragstart=e=>{floorDragID=item.id;e.dataTransfer.setData('text/plain',item.id);e.dataTransfer.effectAllowed='move';};button.ondragover=e=>{if(floorDragID&&floorDragID!==item.id){e.preventDefault();button.classList.add('floor-drop-target');}};button.ondragleave=()=>button.classList.remove('floor-drop-target');button.ondragend=()=>{floorDragID='';for(const b of buttons.children)b.classList.remove('floor-drop-target');};button.ondrop=e=>{e.preventDefault();button.classList.remove('floor-drop-target');const id=floorDragID;floorDragID='';if(id&&id!==item.id&&state.floors[id])queueCommand('floorUpdate',{floor:{id},floorProperties:{swapWith:item.id}});};button.onclick=()=>setFloor(item.id);buttons.append(button);}}
function renderPanels(){
 refreshEditorHistory();
 const gm=isEditorView();renderInteractionMode();refreshGeometry();
 $('noSelection').querySelector('p').textContent=gm?'Выберите элемент сцены или переход':'Здесь появится лист персонажа';
 const elementCount=Object.keys(gm?state.elementCatalog||{}:state.elements||{}).length;$('emptyMap').hidden=!!elementCount;mapTools.updateSceneElementWarning(gm?elementCount:0);renderSceneLocation();
	 renderMembers();renderTokenList();refreshVisionControls();fillProperties();fillElementProperties();fillTransitionProperties();sceneTree.update(state,selectedElement,selectedTransition,gm);mediaMarkLayer();revealPlacedImage();
}
function chooseListedToken(id){
 const token=navigationToken(id);if(!token)return;
 if(usesPlayerInteraction())activatePlayerToken(token,!!state.playerPreview);
 else select(id);
}
function focusListedToken(id){
 const token=navigationToken(id);if(!token)return;
 if(usesPlayerInteraction()){activatePlayerToken(token,true);return;}
 if(id!==selected||sceneUI.current!=='sheet'){select(id);if(selected!==id)return;}
 centerMapToken(token);
}
const tokenContextMenu=document.createElement('div');tokenContextMenu.id='tokenContextMenu';tokenContextMenu.className='token-context-menu';tokenContextMenu.setAttribute('role','menu');tokenContextMenu.hidden=true;document.body.append(tokenContextMenu);
let tokenContextID='';
function closeTokenContextMenu(){tokenContextMenu.hidden=true;tokenContextMenu.replaceChildren();tokenContextID='';}
function equipmentSwitch(snapshot,item){
 const control=document.createElement('button');control.type='button';control.className='equipment-switch';control.setAttribute('role','switch');control.setAttribute('aria-checked',String(!!item.equipped));control.setAttribute('aria-label',`Экипировка: ${snapshot.itemNames?.[item.id]||item.objectId}`);control.title=item.equipped?'Снять предмет':'Надеть предмет';
 const track=document.createElement('span');track.className='equipment-track';const label=document.createElement('span');label.textContent=item.equipped?'Надет':'Снят';control.append(track,label);
 const pending=outbox?.data.queue.some(cmd=>cmd.type==='characterItemEquip'&&cmd.characterId===snapshot.characterId&&cmd.itemId===item.id);
 control.disabled=!!pending||!snapshot.permissions?.edit||!!characterEditSession||state?.playerPreview;
 if(snapshot.presetMode){control.disabled=!characterEditSession||!!characterEditSession.saving;control.onclick=()=>{const d=characterEditSession;if(d?.presetBase){d.inventory=d.inventory.map(x=>x.id===item.id?{...x,equipped:!x.equipped}:x);renderCharacterPanel();}};return control;}
 control.onclick=async()=>{
  control.disabled=true;
  if(!await queueConfigured('characterItemEquip',{characterId:snapshot.characterId,itemId:item.id,equipped:!item.equipped},2))control.disabled=false;
 };return control;
}
function showTokenContextAppearance(id){
 const token=navigationToken(id);if(!token||!isEditorView())return;tokenContextMenu.replaceChildren();
 const back=document.createElement('button');back.type='button';back.textContent='‹ Назад';back.onclick=()=>reopenTokenContextMenu(id);tokenContextMenu.append(back);
 for(const [field,title,min,max,step] of [['size','Размер',MIN_TOKEN_SIZE,MAX_TOKEN_SIZE,'any'],['opacity','Прозрачность',0,1,.05]]){
  const label=document.createElement('label');label.className='token-context-field';label.textContent=title;const input=document.createElement('input');input.type=field==='size'?'number':'range';input.min=min;input.max=max;input.step=step;input.value=token[field]??1;const output=document.createElement('output');const update=()=>{output.textContent=field==='opacity'?`${Math.round(Number(input.value)*100)}%`:'';};update();input.oninput=update;input.onchange=()=>{if(input.checkValidity()&&input.value!==''&&isEditorView()&&navigationToken(id))queueCommand('properties',{token:{id},properties:{[field]:Number(input.value)}});};label.append(input,output);tokenContextMenu.append(label);
 }
 const rect=tokenContextMenu.getBoundingClientRect();tokenContextMenu.style.top=`${Math.max(8,Math.min(rect.top,window.innerHeight-rect.height-8))}px`;
}
function openTokenContextMenu(id,x,y){
 const token=navigationToken(id);if(!token||!isEditorView())return;
 sceneTree.closeMenu();closeTokenContextMenu();tokenContextID=id;
 const option=(title,action,danger=false,stayOpen=false)=>{const button=document.createElement('button');button.type='button';button.setAttribute('role','menuitem');button.textContent=title;button.className=danger?'danger':'';button.onclick=()=>{if(!stayOpen)closeTokenContextMenu();action();};tokenContextMenu.append(button);};
 if(state.initiative?.entries?.some(e=>e.tokenId===id))option('Убрать из пошагового',()=>mapTools.initiative({operation:'remove',tokenId:id}));else option('Добавить в пошаговый',()=>mapTools.editScore(id,token.name,0));
 option('Назначить игроку  ›',()=>showTokenContextOwners(id),false,true);
 if(token.characterInstanceId){
  const entry={id:token.characterInstanceId,name:token.name,tokenId:id,appearance:token.appearance,avatarAssetId:token.asset};
  option('Открыть чарлист',()=>select(id));
  option('Подобрать наряд',()=>{openBestiary();if(bestiary.opened)bestiary.fit([entry]);});
  option('Сменить наряд',()=>bestiary.fit([entry],true));
  option('Статус персонажа…',()=>bestiary.actions.persistence(entry.id));
 }
 const divider=document.createElement('div');divider.className='token-context-divider';tokenContextMenu.append(divider);
 option('Размер и прозрачность  ›',()=>showTokenContextAppearance(id),false,true);
 const route=npcPlayback.plans.get(id)?.plan;
 if(eligibleNPC(token)){
  option('Поведение NPC…',()=>npcManager.open(token.id));
  if(!state.initiative?.inCombat)option('Назначить маршрут NPC…',()=>editNPCRoute(token));
  if(route)option('Остановить маршрут NPC',()=>queueCommand('npcRouteStop',{sceneId:state.scene.id,token:{id,floorId:token.floorId},previewRevision:state.previewRevision||0}));
  if(route?.stop){const note=document.createElement('small');note.textContent=route.stop;tokenContextMenu.append(note);}
 }
 option('Сменить этаж  ›',()=>showTokenContextFloors(id),false,true);
 option('Убрать с карты',()=>{const current=navigationToken(id);if(current&&confirm(`Убрать «${current.name}» с карты?`)){queueCommand('delete',{token:{id}});if(selected===id)select(null);}},true);
 tokenContextMenu.hidden=false;
 const width=tokenContextMenu.offsetWidth,height=tokenContextMenu.offsetHeight;
 tokenContextMenu.style.left=`${Math.max(8,Math.min(x,window.innerWidth-width-8))}px`;
 tokenContextMenu.style.top=`${Math.max(8,Math.min(y,window.innerHeight-height-8))}px`;
 tokenContextMenu.querySelector('button')?.focus();
}
function editNPCRoute(token){
 const context=objectContext(),dialog=document.createElement('dialog'),form=document.createElement('form');
 dialog.className='account-dialog';
 const title=document.createElement('h2');title.textContent='Маршрут NPC';form.append(title);
 const pose=displayedToken(token),goal=npcPlayback.plans.get(token.id)?.plan;
 const field=(title,value,min,max)=>{
  const label=document.createElement('label'),input=document.createElement('input');
  label.textContent=title;Object.assign(input,{type:'number',step:'any',value,required:true});
  if(min!==undefined)input.min=min;
  if(max!==undefined)input.max=max;
  label.append(input);form.append(label);return input;
 };
 const x=field('Координата X',goal?.next?.to.x??goal?.active?.to.x??pose.x),y=field('Координата Y',goal?.next?.to.y??goal?.active?.to.y??pose.y);
 const scale=settingsOf(state).calibration?.metersPerUnit||1;
 const speed=field('Скорость, ед. карты/с',Math.min(10000,Math.max(.001,2/scale)),.001,10000);
 const submit=document.createElement('button'),cancel=document.createElement('button');
 submit.type='submit';submit.className='primary';submit.textContent='Назначить';
 cancel.type='button';cancel.className='subtle';cancel.textContent='Отмена';cancel.onclick=()=>dialog.close();
 form.append(submit,cancel);dialog.append(form);document.body.append(dialog);
 dialog.addEventListener('close',()=>dialog.remove(),{once:true});
 form.onsubmit=e=>{
  e.preventDefault();
  if(!isEditorView()||objectContext()!==context)return dialog.close();
  if(queueCommand('npcRouteSet',{sceneId:state.scene.id,token:{id:token.id,floorId:token.floorId},previewRevision:state.previewRevision||0,
   npcGoal:{point:{x:x.valueAsNumber,y:y.valueAsNumber},speed:speed.valueAsNumber}}))dialog.close();
 };
 dialog.showModal();x.select();
}
function showTokenContextFloors(id){
 const token=navigationToken(id);if(!token)return;tokenContextMenu.replaceChildren();
 const back=document.createElement('button');back.type='button';back.textContent='‹ Назад';back.onclick=()=>reopenTokenContextMenu(id);tokenContextMenu.append(back);
 for(const floor of orderedFloors(state)){const button=document.createElement('button');button.type='button';button.textContent=`${floor.id===token.floorId?'✓  ':'    '}${floor.name}`;button.disabled=floor.id===token.floorId;button.onclick=()=>{queueCommand('properties',{token:{id},properties:{floorId:floor.id}});closeTokenContextMenu();};tokenContextMenu.append(button);}
}
function showTokenContextOwners(id){
 const token=navigationToken(id);if(!token)return;tokenContextMenu.replaceChildren();
 const back=document.createElement('button');back.type='button';back.textContent='‹ Назад';back.onclick=()=>reopenTokenContextMenu(id);tokenContextMenu.append(back);
 const owners=new Set(token.ownerIds||[]),players=Object.values(state.members).filter(member=>!isGM(member)&&(!member.revoked||owners.has(member.id)));
 if(!players.length){const empty=document.createElement('div');empty.className='token-context-empty';empty.textContent='В сцене пока нет игроков';tokenContextMenu.append(empty);return;}
 for(const member of players){const button=document.createElement('button');button.type='button';button.textContent=`${owners.has(member.id)?'✓  ':'    '}${member.name}`;button.onclick=()=>{const current=new Set(navigationToken(id)?.ownerIds||[]);if(current.has(member.id))current.delete(member.id);else current.add(member.id);queueCommand('properties',{token:{id},properties:{ownerIds:[...current]}});closeTokenContextMenu();};tokenContextMenu.append(button);}
 const settings=document.createElement('button');settings.type='button';settings.textContent='Все настройки владения…';settings.onclick=()=>{closeTokenContextMenu();openTokenSettings(id);};tokenContextMenu.append(settings);
}
function reopenTokenContextMenu(id){const rect=tokenContextMenu.getBoundingClientRect();openTokenContextMenu(id,rect.left,rect.top);}
function openTokenSettings(id){select(id);if(selected!==id)return;characterSettingsOpen=true;updateCharacterPanelMode();$('properties').scrollIntoView({block:'nearest'});}
document.addEventListener('pointerdown',event=>{if(!tokenContextMenu.hidden&&!event.target.closest('#tokenContextMenu'))closeTokenContextMenu();if(!tokenCreateControls.hidden&&!event.target.closest('#tokenCreateControls,#add'))closeTokenCreatePanel();});
function textControl(target){
 return target?.isContentEditable||target?.closest?.('input:not([type="range"],[type="checkbox"],[type="radio"],[type="button"]),textarea,select,[role="textbox"],[role="searchbox"],[role="combobox"]');
}
function cancelMapInteraction(event){
 if(drag?.type==='tokenGroup'){drag=null;dirty=true;return true;}
 if(mapFrame){mapFrame=null;dirty=true;return true;}
 if(mapTools.hand){mapTools.activate('cursor');return true;}
 if(framedTokens){framedTokens=null;dirty=true;return true;}
 if(mapTools.combatTracker.picking){mapTools.combatTracker.pick(false);return true;}
 if(!tokenContextMenu.hidden){closeTokenContextMenu();return true;}
 if(npcManager.escape())return true;
 if(sceneTree.contextMenu){sceneTree.closeMenu();return true;}
 if(sceneTree.drag){sceneTree.cancelDrag();return true;}
 if(mediaLibrary.pointer||mediaLibrary.ui.viewMenu.open){mediaLibrary.finishDrag();mediaLibrary.ui.viewMenu.open=false;return true;}
 if(sceneUI.current==='media'&&sceneTree.closeFloorVisibility())return true;
 if(obstacleEditor.keydown(event))return true;
 if(areaEditor.tool){
  if(areaEditor.gesture||areaEditor.selected)areaEditor.keydown(event);
  else setAreaTool(areaEditor.kind,'');
  return true;
 }
 if(transitionDraft){cancelTransitionDraft();return true;}
 if(['element','assetGroup','assetArea','transitionTransform'].includes(drag?.type)){endDrag(false);return true;}
 if(assetAreaTool){setAssetAreaTool(false);return true;}
 if(mapTools.mode&&mapTools.escape(event))return true;
 if(actionTargetPicker.request){actionTargetPicker.close();return true;}
 if(drag?.type==='vision'){endDrag(false);return true;}
 if(handleTokenControlKey(event))return true;
 if(mapTools.escape(event))return true;
 if(transitionsOpen&&!textControl(event.target)){setTransitionsOpen(false);return true;}
 return false;
}
window.addEventListener('keydown',event=>{
 if(event.key!=='Escape'||event.defaultPrevented||event.isComposing||!state)return;
 if(sceneUI?.cancelTabDrag()){event.preventDefault();event.stopImmediatePropagation();return;}
 if(sheetEdit||document.querySelector('dialog:modal,.map-menu[open],.header-menu[open],.action-shortcut-execution:not([hidden])'))return;
 if(event.target.closest?.('.tree-rename,.npc-manager .group-edit,.npc-manager #newGroupName'))return;
 if(!event.repeat&&!cancelMapInteraction(event)){
  if(!state.playerPreview||sheetEdit||textControl(event.target)||document.querySelector('.header-menu[open]'))return;
  requestPlayerPreview(false);
 }
 event.preventDefault();event.stopImmediatePropagation();
},true);
document.addEventListener('keydown',event=>{
 if(event.key!=='Escape'||event.defaultPrevented||event.isComposing||!sheetEdit||document.querySelector('dialog:modal,.map-menu[open],.header-menu[open]')||!characterTracePanel.host.hidden)return;
 event.preventDefault();event.stopImmediatePropagation();if(!event.repeat)$('characterMechanicsToggle').click();
},true);
installPopupEscape(event=>state&&!textControl(event.target)&&!event.target.closest?.('.tree-rename, #dicePanel'));
document.addEventListener('keydown',event=>{
 if(event.key!=='Escape'||event.defaultPrevented||event.isComposing||event.repeat||sheetEdit||!state||textControl(event.target)||document.querySelector('dialog:modal'))return;
 if(!drag&&!actionTargetPicker.request&&actionProgressPanel.rollHUD.fold()){event.preventDefault();return;}
 if(!selected&&!selectedElement&&!selectedTransition)return;
 event.preventDefault();event.stopImmediatePropagation();
 if(selected)select(null);
 else if(selectedElement)selectElement(null);
 else{selectedTransition='';fillTransitionProperties();}
},true);
document.addEventListener('scroll',()=>closeTokenContextMenu(),true);
// Only list entries near the scroll viewport retain decoded avatar URLs.
const visibleTokenAvatars=new Set();
const tokenAvatarObserver=typeof IntersectionObserver==='undefined'?null:new IntersectionObserver(entries=>{
 for(const entry of entries){
  const row=entry.target.closest('.token-row'),id=row?.dataset.tokenId;if(!id||!tokenRows.has(id))continue;
  if(entry.isIntersecting){visibleTokenAvatars.add(id);updateTokenRowAvatar(id,entry.target.dataset.avatarAsset||'',entry.target);}
  else{visibleTokenAvatars.delete(id);updateTokenRowAvatar(id,'',entry.target);}
 }
},{root:$('tokens'),rootMargin:'72px'});
function createTokenRow(id){
 const row=document.createElement('div');row.className='token-row';row.dataset.tokenId=id;
 const main=document.createElement('button');main.type='button';main.className='token-row-main';main.title='Открыть лист персонажа (двойной клик — центрировать)';
 const swatch=document.createElement('span');swatch.className='swatch';const image=document.createElement('img');image.alt='';image.hidden=true;const fallback=document.createElement('span');swatch.append(image,fallback);
 const info=document.createElement('span');info.className='token-row-info';const name=document.createElement('span');name.className='row-name';const locator=document.createElement('small');locator.className='token-row-location';info.append(name,locator);main.append(swatch,info);
 const focus=document.createElement('button');focus.type='button';focus.className='token-row-control token-row-focus';focus.title='Центрировать на карте';focus.setAttribute('aria-label','Центрировать на карте');focus.innerHTML='<svg viewBox="0 0 24 24" width="19" height="19" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" aria-hidden="true"><circle cx="12" cy="12" r="5"/><path d="M12 2v5m0 10v5M2 12h5m10 0h5"/></svg>';
 row.append(main,focus);
 row.onclick=e=>{if(e.target.closest('.token-row-control'))return;chooseListedToken(id);};
 row.ondblclick=e=>{if(e.target.closest('.token-row-control'))return;e.preventDefault();focusListedToken(id);};
 focus.onclick=e=>{e.stopPropagation();focusListedToken(id);};
 row.ondragstart=e=>{if(!isEditorView()){e.preventDefault();return;}e.dataTransfer.effectAllowed='move';e.dataTransfer.setData('text/plain',id);row.classList.add('dragging');};
 row.ondragend=()=>{row.classList.remove('dragging');for(const group of $('tokens').querySelectorAll('.token-floor-group'))group.classList.remove('drag-over');};
 tokenRows.set(id,row);$('tokens').append(row);tokenAvatarObserver?.observe(swatch);return row;
}
async function updateTokenRowAvatar(id,assetID,swatch){
 const current=tokenRowAvatars.get(id);if(current?.asset===assetID)return;if(current){current.controller?.abort();if(current.url)URL.revokeObjectURL(current.url);tokenRowAvatars.delete(id);}const image=swatch.querySelector('img'),fallback=swatch.querySelector('span');image.hidden=true;image.removeAttribute('src');fallback.hidden=false;if(!assetID)return;
 const controller=new AbortController(),entry={asset:assetID,controller,url:''};tokenRowAvatars.set(id,entry);try{const blob=await loadDefinitionAvatar(assetID,controller.signal);if(controller.signal.aborted||tokenRowAvatars.get(id)!==entry||!swatch.isConnected)return;entry.url=URL.createObjectURL(blob);image.src=entry.url;image.hidden=false;fallback.hidden=true;}catch{}finally{if(entry.controller===controller)entry.controller=null;}
}
function updateTokenRow(t){
 if(isEditorView())return; // GM uses the bestiary instead of the legacy list.
 let row=tokenRows.get(t.id);if(!row)row=createTokenRow(t.id);
 row.className='token-row'+(t.id===selected?' selected':'')+(t.id===state?.activeTokenId?' active':'');row.draggable=isEditorView();const [swatch,info]=row.firstElementChild.children;swatch.style.background=t.color;swatch.querySelector('span').textContent=t.name.slice(0,1)||'◆';swatch.dataset.avatarAsset=avatarKey(t.asset||state?.tokenListAvatars?.[t.id],t.appearance);if(!tokenAvatarObserver||visibleTokenAvatars.has(t.id))updateTokenRowAvatar(t.id,swatch.dataset.avatarAsset,swatch);info.firstElementChild.textContent=t.name;info.lastElementChild.textContent=isEditorView()?`#${t.id.slice(0,6)}`:`${state?.floors?.[t.floorId]?.name||'Этаж'} · #${t.id.slice(0,6)}`;row.firstElementChild.setAttribute('aria-label',`Открыть лист: ${t.name}`);
 $('emptyTokens').hidden=tokenRows.size>0;
}
function removeTokenRow(id){const row=tokenRows.get(id),avatar=tokenRowAvatars.get(id);avatar?.controller?.abort();if(avatar?.url)URL.revokeObjectURL(avatar.url);tokenRowAvatars.delete(id);if(row){const swatch=row.querySelector('.swatch');if(swatch)tokenAvatarObserver?.unobserve(swatch);visibleTokenAvatars.delete(id);row.remove();tokenRows.delete(id);}if(tokenContextID===id)closeTokenContextMenu();$('emptyTokens').hidden=tokenRows.size>0;}
function renderTokenList(){
 if(!state)return;$('revision').textContent=`Ревизия ${state.revision}`;
 if(isEditorView()){for(const id of tokenRows.keys())removeTokenRow(id);$('tokens').replaceChildren();return;}
 const listed=Object.values(state.ownedTokens||{}),ids=new Set(listed.map(t=>t.id));
 for(const id of tokenRows.keys())if(!ids.has(id))removeTokenRow(id);
 for(const t of listed)updateTokenRow(t);
 $('tokens').replaceChildren();
 /* Legacy GM list, disabled while the bestiary is the character catalogue.
 if(isEditorView())for(const floor of orderedFloors(state)){
  const floorTokens=listed.filter(token=>token.floorId===floor.id).sort((a,b)=>a.name.localeCompare(b.name)||a.id.localeCompare(b.id));
  const group=document.createElement('section');group.className='token-floor-group';group.dataset.floorId=floor.id;
  const heading=document.createElement('div');heading.className='token-floor-heading';heading.innerHTML=`<span>${floor.name}</span><small>${floorTokens.length}</small>`;group.append(heading);
  const rows=document.createElement('div');rows.className='token-floor-rows';for(const token of floorTokens)rows.append(tokenRows.get(token.id));group.append(rows);
  group.ondragover=event=>{if(event.dataTransfer.types.includes('text/plain')){event.preventDefault();event.dataTransfer.dropEffect='move';group.classList.add('drag-over');}};
  group.ondragleave=event=>{if(!group.contains(event.relatedTarget))group.classList.remove('drag-over');};
  group.ondrop=event=>{event.preventDefault();group.classList.remove('drag-over');const id=event.dataTransfer.getData('text/plain'),token=navigationToken(id);if(token&&token.floorId!==floor.id)queueCommand('properties',{token:{id},properties:{floorId:floor.id}});};
  $('tokens').append(group);
 }else */
 for(const token of listed.sort((a,b)=>a.name.localeCompare(b.name)||a.id.localeCompare(b.id)))$('tokens').append(tokenRows.get(token.id));
 $('emptyTokens').hidden=ids.size>0;
}
function fillCatalogSelect(control,items,emptyText){const selectedValue=control.value;control.replaceChildren();const empty=document.createElement('option');empty.value='';empty.textContent=emptyText;control.append(empty);for(const item of items){const option=document.createElement('option');option.value=item.id;option.textContent=item.name||item.id;control.append(option);}if(items.some(item=>item.id===selectedValue))control.value=selectedValue;}
function cancelCharacterStatTimers(characterID='',discard=false){for(const [key,timer]of characterStatTimers)if(!characterID||key.startsWith(`${characterID}/`)){clearTimeout(timer);characterStatTimers.delete(key);}if(discard&&characterID)characterDrafts.delete(characterID);}
function characterEditFields({avatarAssetId,artworkPath,portraitAssetId,portraitPath,portraitText,hotkeys,reactionPolicies,...fields}){return fields;}
function sameCharacterEditInstance(expected,actual){return sameVisibleData(characterEditFields(expected),characterEditFields(actual));}
function onCharacterWatchChange(snapshot,reason,characterID){
 if(!snapshot&&reason==='accessRevoked'&&!isEditorView())sceneUI?.selectionGone();
 if(presetSheetState){characterWatchReason=snapshot?'':reason;return;}
 if(drag?.combat){invalidateCrossingPreview();dirty=true;}
 const d=characterEditSession;
 const pendingPreparation=actionTargetPicker.request;
 if(pendingPreparation?.preparation){
  const a=pendingPreparation.action,p=pendingPreparation.preparation;
  const current=snapshot?.characterId===a.characterId?actionPreviewForSource(snapshot,a.actionId,a.sourceId)?.reactionQuotes:undefined;
  if(!snapshot||snapshot.characterId!==a.characterId||!sameVisibleData(p.quotes,current)||p.registryRevision!==snapshot.registryRevision||p.combatSettingsRevision!==snapshot.combatSettingsRevision){actionTargetPicker.close();toast('Условия подготовки изменились. Выберите область заново.');}
 }
 if(snapshot&&d?.characterId===snapshot.characterId&&!d.saving&&(d.registryRevision!==snapshot.registryRevision||!sameCharacterEditInstance(d.expectedInstance,snapshot.instance))){
  if(characterEditHasChanges()||d.invalid.size)d.conflict=true;
  else Object.assign(d,makeCharacterEdit(snapshot));
 }
 characterWatchReason=snapshot?'':reason;
 if(!snapshot){
  const revoked=reason==='accessRevoked'||reason==='unavailable'||reason==='closed';
  cancelCharacterStatTimers(characterID,revoked);
  if(revoked)for(const key of [...pendingNewStats])if(key.startsWith(`${characterID}/`))pendingNewStats.delete(key);
  if(characterAvatarMedia.controller||characterAvatarMedia.failed)showCharacterAvatar('','');
 }
 updateInspectorState(!!snapshot);
}
function avatarPath(assetID,sceneView){
 const query=new URLSearchParams({session:credentials.session});
 if(sceneView&&state?.scene){
  query.set('scene',state.scene.id);
  if(state.activeTokenId)query.set('activeTokenId',state.activeTokenId);
  if(state.playerPreview&&state.previewAssetKey)query.set('previewKey',state.previewAssetKey);
 }
 if(state?.visionAssetKey){query.set('scene',state.scene.id);query.set('visionKey',state.visionAssetKey);}
 return `/api/asset/${encodeURIComponent(assetID)}/avatar.png?${query}`;
}
function sheetAvatarSource(snapshot,draft){
 return draft?.avatarFile||avatarKey(draft?.selectedMediaAsset||(draft?.placeholderAvatar?'':snapshot.effective?.avatarAssetId),snapshot.instance.appearance);
}
function showCharacterAvatar(source,characterID){
 const scope=characterID?`${credentials.session}/${state?.you?.id||''}/${characterID}`:'';
 characterAvatarMedia.set(source,scope,error=>toast(error.message));
 $('characterAvatarEmpty').hidden=!$('characterAvatar').hidden;
}
function confirmMechanicalEdit(snapshot){if(!snapshot?.permissions?.manage)return false;const instance=snapshot.instance;if(bestiary.actions.inCollection(snapshot.characterId)||!instance?.presetId||instance.materialized||confirmedMechanicalEdits.has(instance.id))return true;if(!confirm('Изменение механики создаст самостоятельный снимок персонажа. Дальнейшие изменения механики шаблона перестанут применяться. Продолжить?'))return false;confirmedMechanicalEdits.add(instance.id);return true;}
function queueCharacterStat(characterID,statID,value,isNew=false){if(!confirmMechanicalEdit(sheetSnapshot()))return false;if(!sheetSnapshot()?.permissions?.edit||characterWatch.characterId!==characterID)return false;if(outbox?.data.queue.some(command=>command.type==='characterStatSet'&&command.characterId===characterID&&command.statId===statID&&sameValue(command.statValue,value)))return true;if(isNew)pendingNewStats.add(`${characterID}/${statID}`);return queueConfigured('characterStatSet',{characterId:characterID,statId:statID,statValue:value},1);}
function scheduleCharacterStat(characterID,statID,value){characterDrafts.set(characterID,statID,value);const key=`${characterID}/${statID}`;clearTimeout(characterStatTimers.get(key));characterStatTimers.set(key,setTimeout(()=>{characterStatTimers.delete(key);if(characterWatch.characterId===characterID&&sheetSnapshot()?.permissions?.edit)queueCharacterStat(characterID,statID,value);},FORM_AUTOSAVE_DELAY));}
function makeCharacterStatInput(snapshot,statID,definition,value){
 const input=document.createElement('input');input.dataset.statId=statID;
 input.disabled=!snapshot.permissions?.manage||!isEditorView();
 if(definition.type==='boolean'){input.type='checkbox';input.checked=!!value.value;}
 else{input.type=definition.type==='string'?'text':'number';input.value=statInputValue(value);if(definition.type==='integer')input.step='1';else if(definition.type==='number')input.step='any';}
 const remember=()=>{try{const next=statValueFromInput(definition.type,input.value,input.checked);scheduleCharacterStat(snapshot.characterId,statID,next);}catch(error){input.setCustomValidity(error.message);return false;}input.setCustomValidity('');return true;};
 input.addEventListener('input',remember);
 input.addEventListener('change',()=>{if(remember()){const key=`${snapshot.characterId}/${statID}`;clearTimeout(characterStatTimers.get(key));characterStatTimers.delete(key);queueCharacterStat(snapshot.characterId,statID,characterDrafts.get(snapshot.characterId)[statID]);}});
 input.addEventListener('blur',()=>{if(input.checkValidity()&&Object.hasOwn(characterDrafts.get(snapshot.characterId),statID))queueCharacterStat(snapshot.characterId,statID,characterDrafts.get(snapshot.characterId)[statID]);});
 return input;
}
function createStatDerivedFields(fields,statID,inspectable=false,definition){
 const derived=fields?.derived||[];
 if(!derived.length)return null;
 const list=document.createElement('div');list.className='character-stat-derived';
 for(const field of derived){
  const item=document.createElement('span');item.className='character-stat-derived-item';
  const label=document.createElement('span');label.className='character-stat-derived-label';label.textContent=detailedRules()?field.name:derivedDisplayName(definition,field.name);
  const value=document.createElement('strong');value.className='character-stat-derived-value'+(inspectable?' character-stat-inspect-source':'');value.textContent=displayRulesetValue(field.value);
  if(isEditorView())item.title=`stat.${statID}.${field.name}`;
  item.append(value,label);list.append(item);
 }
 return list;
}
function playerStatInput(statID,definition,value,fields){
 const d=playerCharacterDraft,input=document.createElement('input');
 input.className='character-inline-input';input.type=definition.type==='boolean'?'checkbox':definition.type==='string'?'text':'number';
 if(input.type==='number')input.step=definition.type==='number'?'any':'1';
 if(input.type==='checkbox')input.checked=!!value.value;else input.value=statInputValue(value);
 input.setAttribute('aria-label',`${definition.name||statID}: значение персонажа`);
 const original=fields?.base!==undefined?{type:definition.type,value:fields.base}:sheetSnapshot()?.effective?.stats?.[statID];
 const update=()=>{
  if(playerCharacterDraft!==d)return;
  try{
   const next=statValueFromInput(definition.type,input.value,input.checked);
   if(JSON.stringify(next)===JSON.stringify(original))delete d.stats[statID];else d.stats[statID]=next;
   d.invalid.delete(statID);input.classList.remove('character-edit-invalid');input.removeAttribute('aria-description');
  }catch(error){d.invalid.add(statID);input.classList.add('character-edit-invalid');input.setAttribute('aria-description',error.message);}
  updateEditButtons();
 };
 input.oninput=update;input.onchange=update;input.onblur=update;
 input.onkeydown=event=>{if(event.key==='Enter'){event.preventDefault();input.blur();}if(event.key==='Escape'){event.preventDefault();if(input.type==='checkbox')input.checked=!!original?.value;else input.value=statInputValue(original);update();input.blur();}};
 return input;
}
function renderStatTokenStates(card,snapshot,id,grouped){
 const old=card.querySelector('.character-token-states');
 if(!isEditorView()||!Object.hasOwn(state?.combatSettings?.stats||{},id)){old?.remove();return;}
 const rules=grouped.get(id)||[];
 if(!rules.some(rule=>!rule.disabled)){old?.remove();return;}
 const confirmed=characterEditSession&&sheetSnapshot()?.characterId===snapshot.characterId?sheetSnapshot():snapshot;
 const actual=confirmed.effective?.resources?.[id]?.current??confirmed.effective?.stats?.[id];
 const box=document.createElement('div');box.className='character-token-states';
 for(const rule of rules){
  if(rule.disabled)continue;
  const entry=document.createElement('span');entry.className='character-token-state-rule';
  const active=tokenStateMatches(rule,actual);entry.classList.toggle('is-active',active);
  const dot=document.createElement('span');dot.className='character-token-state-dot';dot.style.backgroundColor=rule.color;
  const text=document.createElement('span');text.textContent=`${rule.label} (${tokenStateCondition(rule)})${active?' · условие выполнено':''}`;
  entry.append(dot,text);box.append(entry);
 }
 if(old)old.replaceWith(box);else card.append(box);
}
function renderCharacterStats(snapshot,visibleKeys=null){
 const container=$('characterStats'),editor=$('characterStatEditor');container.replaceChildren();editor.replaceChildren();
 const grouped=tokenStateRulesByStat(state?.combatSettings);
 const effective=snapshot.effective?.stats||{},drafts=characterDrafts.get(snapshot.characterId),ids=Object.keys(effective).sort((a,b)=>(snapshot.statDefinitions?.[a]?.name||a).localeCompare(snapshot.statDefinitions?.[b]?.name||b)||a.localeCompare(b));
 for(const statID of ids){
  if(visibleKeys&&!visibleKeys.has(`stat:${statID}`))continue;
  const definition=snapshot.statDefinitions?.[statID]||{id:statID,name:statID,type:effective[statID].type},server=effective[statID],value=characterEditSession?server:(Object.hasOwn(drafts,statID)?drafts[statID]:server);
  const card=document.createElement('div');card.className='character-stat-card';card.dataset.sheetItem=`stat:${statID}`;
  const title=definition.name||statID,fields=snapshot.statFields?.[statID];
  const main=document.createElement('div');main.className='character-stat-main';
  const name=document.createElement('span');name.className='character-stat-name';name.textContent=title;
  const original=sheetSnapshot()?.effective?.stats?.[statID];
  const shown=characterEditSession&&original?original:value;
  const editable=sheetEdit&&!!characterEditSession&&snapshot.permissions?.manage&&isEditorView()&&(!snapshot.presetMode||definition.default!=null);
  const slot=document.createElement('span');slot.className='character-stat-value-slot';
  const output=document.createElement('strong');output.className='character-stat-value'+(definition.type==='string'?' character-stat-text-value':'');
  output.textContent=definition.type==='boolean'?(shown.value?'Да':'Нет'):displayRulesetValue(shown.value);
  if(isEditorView())output.title=`stat.${statID} · эффективное значение`;
  if(detailedRules())output.classList.add('character-stat-inspect-source');
  slot.append(output);
  const useTraceEditor=isEditorView()&&snapshot.permissions?.manage&&definition.type==='integer'&&!!(snapshot.traceAvailable||snapshot.statTraces)&&!!definition.v04;
  if(editable && !useTraceEditor){
   const gmDraft=characterEditSession,playerDraft=playerCharacterDraft;
   const base=playerDraft?.stats?.[statID]??gmDraft?.stats?.[statID]
    ??(fields?.base!==undefined?{type:definition.type,value:fields.base}:value);
   const input=gmDraft?editInput(statID,'stat',definition,base):playerStatInput(statID,definition,base,fields);
   input.classList.add('character-stat-inline-input');input.hidden=true;
   if(isEditorView())input.title=`stat.${statID}.default · значение этого персонажа`;
   output.classList.add('character-stat-clickable');output.tabIndex=0;output.setAttribute('role','button');output.setAttribute('aria-label',`Изменить ${title}`);
   const activate=()=>{output.hidden=true;input.hidden=false;slot.classList.add('active');updateEditButtons();input.focus();if(input.type!=='checkbox')input.select();};
   output.onclick=activate;output.onkeydown=event=>{if(event.key==='Enter'||event.key===' '){event.preventDefault();activate();}};
   input.addEventListener('blur',()=>{
    if(input.checkValidity())output.textContent=definition.type==='boolean'?(input.checked?'Да':'Нет'):input.value;
    input.hidden=true;output.hidden=false;slot.classList.remove('active');updateEditButtons();
   });
   slot.append(input);
  }
  if(useTraceEditor||(!editable&&canReadStatTrace(snapshot)&&!!definition.v04)){
   output.classList.add('character-stat-clickable');output.tabIndex=0;output.setAttribute('role','button');output.setAttribute('aria-label',`Открыть расчёт: ${title}`);
   output.onclick=()=>{hideStatInspection();openCharacterTrace(sheetSnapshot()||snapshot,statID);};
   output.onkeydown=e=>{if(e.key==='Enter'||e.key===' '){e.preventDefault();output.click();}};
  }
  main.append(slot,name);
  card.append(main);
  const derived=snapshot.sheetEntries?.[`stat:${statID}`]?.derived==='hidden'&&!sheetEdit?null:createStatDerivedFields(fields,statID,detailedRules(),definition);
  if(derived){
   if(canReadStatTrace(snapshot))for(const value of derived.querySelectorAll('.character-stat-derived-value')){
    value.classList.add('character-stat-clickable');value.tabIndex=0;value.setAttribute('role','button');
    value.onclick=()=>{hideStatInspection();openCharacterTrace(sheetSnapshot()||snapshot,statID);};
    value.onkeydown=e=>{if(e.key==='Enter'||e.key===' '){e.preventDefault();value.click();}};
   }
   card.append(derived);
  }
  renderStatTokenStates(card,snapshot,statID,grouped);
  addStatInspection(card,snapshot,statID);
  container.append(card);
  if(definition.v04||characterEditSession||!snapshot.permissions?.manage||!isEditorView())continue;
  const row=document.createElement('div');row.className='character-stat-edit';const label=document.createElement('label');label.textContent=title;label.append(makeCharacterStatInput(snapshot,statID,definition,value));row.append(label);
  const remove=document.createElement('button');remove.type='button';remove.className='subtle character-parameter-remove';remove.textContent='Убрать';remove.title='Убрать характеристику у этого персонажа';remove.onclick=()=>removeCharacterParameter(snapshot,statID,title);row.append(remove);
  editor.append(row);
 }
 if(!ids.length)container.textContent='Нет характеристик.';
 $('characterParameterAdd').hidden=!characterEditSession;
}
function movementSheetValue(resource){return `${formatMovement(Number(resource.current.value),settingsOf(state))} / ${formatMovement(Number(resource.initial.value),settingsOf(state))}`;}
function refreshMovementSheet(){const snapshot=sheetSnapshot();if(!snapshot)return;for(const input of document.querySelectorAll('[data-movement-resource]')){const resource=snapshot.effective?.resources?.[input.dataset.movementResource];if(resource)input.value=movementSheetValue(resource);}}
function createCharacterResourceInput(snapshot,statID,definition,resource,field){
 const input=document.createElement('input');input.type=definition.type==='boolean'?'checkbox':definition.type==='string'?'text':'number';
 if(input.type==='number')input.step=definition.type==='integer'?'1':'any';
 if(input.type==='checkbox')input.checked=!!resource[field].value;else input.value=statInputValue(resource[field]);
 input.disabled=field==='current'?!snapshot.permissions?.edit:!snapshot.permissions?.manage||!isEditorView();
 input.setAttribute('aria-label',`${definition.name||statID}: ${field==='current'?'текущее':'начальное'} значение`);
 input.onchange=()=>{try{const value=statValueFromInput(definition.type,input.value,input.checked);if(field==='initial'&&!confirmMechanicalEdit(sheetSnapshot()||snapshot))return;const payload={characterId:snapshot.characterId,statId:statID,statValue:value};if(field==='current')queueCommand('characterResourceCurrentSet',payload);else queueConfigured('characterResourceInitialSet',payload,1);}catch(error){toast(error.message);}};
 return input;
}
function renderCharacterResources(snapshot,visibleKeys=null){
 const container=$('characterResources'),editor=$('characterResourceInitialEditor');container.replaceChildren();editor.replaceChildren();
 const resources=snapshot.effective?.resources||{},grouped=tokenStateRulesByStat(state?.combatSettings);
 for(const [statID,resource] of Object.entries(resources).sort(([a],[b])=>(snapshot.statDefinitions?.[a]?.name||a).localeCompare(snapshot.statDefinitions?.[b]?.name||b)||a.localeCompare(b))){
  if(visibleKeys&&!visibleKeys.has(`stat:${statID}`))continue;
  const definition=snapshot.statDefinitions?.[statID]||{type:resource.initial.type,name:statID};
  const row=document.createElement('section');row.className='character-resource-card';
  const head=document.createElement('div');head.className='character-stat-main character-resource-head';
  const title=document.createElement('strong');title.className='character-stat-name';title.textContent=definition.name||statID;
  const edit=document.createElement('div');edit.className='character-resource-controls';
  const input=characterEditSession&&snapshot.permissions?.manage&&!snapshot.presetMode
   ?editInput(statID,'resource',definition,resource.current,'current')
   :createCharacterResourceInput(snapshot,statID,definition,resource,'current');
  if(snapshot.presetMode){input.disabled=true;input.onchange=null;}
  if(definition.budget&&!definition.movement&&!characterEditSession&&!snapshot.permissions?.manage){input.dataset.combatBudget='true';if(state?.initiative?.inCombat){input.disabled=true;input.title='Боевой ресурс списывается действиями';}}
  if(definition.movement&&!characterEditSession){input.type='text';input.value=movementSheetValue(resource);input.readOnly=true;input.disabled=true;input.onchange=null;input.dataset.movementResource=statID;input.title='Перемещение списывается при подтверждении движения; внутренние значения рулсета — миллиметры';}
  input.classList.add('character-resource-value-input');if(!isEditorView()&&canReadStatTrace(snapshot)){
   title.classList.add('character-stat-clickable');title.tabIndex=0;title.setAttribute('role','button');title.setAttribute('aria-description','Открыть расчёт ресурса');title.onclick=()=>{hideStatInspection();openCharacterTrace(sheetSnapshot()||snapshot,statID);};title.onkeydown=e=>{if(e.key==='Enter'||e.key===' '){e.preventDefault();title.click();}};
  }if(isEditorView()&&snapshot.permissions?.manage){
   input.classList.add('character-stat-inspect-source');
   if(snapshot.traceAvailable||snapshot.statTraces)input.addEventListener('pointerdown',e=>{e.preventDefault();hideStatInspection();openCharacterTrace(sheetSnapshot()||snapshot,statID);});
  }
  if(input.type==='number'){
   const decrement=document.createElement('button'),increment=document.createElement('button');
   for(const [button,delta,label] of [[decrement,-1,'−'],[increment,1,'+']]){
    button.type='button';button.className='subtle character-resource-step';button.textContent=label;
    button.disabled=input.disabled;button.setAttribute('aria-label',`${definition.name||statID}: ${delta>0?'увеличить':'уменьшить'} на 1`);
    button.onclick=()=>{const next=Number(input.value)+delta;if(!Number.isFinite(next)||(definition.type==='integer'&&!Number.isSafeInteger(next)))return;input.value=String(next);input.onchange();};
   }
   edit.append(decrement,input,increment);
  }else edit.append(input);
  head.append(edit,title);row.append(head);
  if(snapshot.presetMode&&characterEditSession&&definition.default!=null){
   const base=document.createElement('label');base.textContent='Начальное значение';base.append(editInput(statID,'resource',definition,characterEditSession.resourceInitial[statID],'initial'));row.append(base);
  }
  if(definition.budget||definition.movement||definition.refill||snapshot.combatRefills?.[statID]&&snapshot.combatRefills[statID]!=='never'){const phase=snapshot.combatRefills?.[statID]||definition.refill||(definition.movement?'turn_start':definition.budget?'turn_end':'never'),hint=document.createElement('small');hint.className='muted';hint.textContent=`${definition.budget||definition.movement?'На боевой панели · ':''}${phase==='turn_end'?'Восстановление в конце хода':phase==='turn_start'?'Восстановление в начале хода':phase==='each_turn_start'?'Восстановление в начале каждого хода':phase==='other_turn_start'?'Восстановление в начале чужого хода':phase==='round_start'?'Восстановление в начале раунда':phase==='cycle_start'?'Восстановление в начале цикла':'Без автоматического восстановления'}`;row.append(hint);}
  if(definition.type==='integer'||definition.type==='number'){
   const maximum=Number(resource.initial?.value),current=Number(resource.current?.value);
   if(Number.isFinite(maximum)&&maximum>0&&Number.isFinite(current)){
    const meter=document.createElement('div');meter.className='character-resource-meter';meter.setAttribute('role','progressbar');meter.setAttribute('aria-label',`${definition.name||statID}: заполнение`);meter.setAttribute('aria-valuenow',String(current));meter.setAttribute('aria-valuemin','0');meter.setAttribute('aria-valuemax',String(maximum));
    const fill=document.createElement('div');fill.className='character-resource-meter-fill';fill.style.width=`${Math.max(0,Math.min(100,current/maximum*100))}%`;meter.append(fill);row.append(meter);
   }
  }
  row.dataset.sheetItem=`stat:${statID}`;
  const fields=snapshot.statFields?.[statID];
  const derived=snapshot.sheetEntries?.[`stat:${statID}`]?.derived==='hidden'&&!sheetEdit?null:createStatDerivedFields(fields,statID,detailedRules(),definition);
  if(derived){if(canReadStatTrace(snapshot))for(const value of derived.querySelectorAll('.character-stat-derived-value')){
   value.classList.add('character-stat-clickable');value.tabIndex=0;value.setAttribute('role','button');
   value.onclick=()=>{hideStatInspection();openCharacterTrace(sheetSnapshot()||snapshot,statID);};
   value.onkeydown=e=>{if(e.key==='Enter'||e.key===' '){e.preventDefault();value.click();}};
  }row.append(derived);}
  renderStatTokenStates(row,snapshot,statID,grouped);
  addStatInspection(row,snapshot,statID);
  container.append(row);
  if(!definition.v04&&!characterEditSession&&snapshot.permissions?.manage&&isEditorView()){
   const row=document.createElement('div');row.className='character-resource-initial';const label=document.createElement('label');label.textContent=definition.name||statID;label.append(createCharacterResourceInput(snapshot,statID,definition,resource,'initial'));const remove=document.createElement('button');remove.type='button';remove.className='subtle character-parameter-remove';remove.textContent='Убрать';remove.onclick=()=>removeCharacterParameter(snapshot,statID,definition.name||statID);row.append(label,remove);editor.append(row);
  }
 }
 if(!container.children.length)container.textContent='Нет характеристик с отслеживаемым значением.';
 updateCharacterParameterOptions(snapshot);
}
// The inventory snapshot currently carries item ID, object ID and equipped state.
// Display only information actually provided by the server; item art/details can
// be added when the object snapshot exposes public media and descriptions.
let characterBrowseID='',characterBrowseAction='',characterBrowseItem='',characterBrowseOpen=false;
let characterInventoryFilter='all',characterEffectFilter='active';
let inventoryMoveNotice;
let characterSearchQuery='',characterSearchResults=null;
const characterSearching=()=>!sheetEdit&&!!normalizeSheetSearch(characterSearchQuery);
function characterInspectorFrame(title,subtitle){
 const detail=$('characterTableInspector');if(!detail)return null;
 detail.replaceChildren();
 const head=document.createElement('div');head.className='character-table-detail-head';
 const label=document.createElement('div');const name=document.createElement('strong');name.textContent=title;
 const smaller=document.createElement('small');smaller.textContent=subtitle;label.append(name,smaller);
 const close=document.createElement('button');close.type='button';close.className='subtle character-table-detail-close';close.textContent='×';close.title='Закрыть подробности';close.setAttribute('aria-label','Закрыть подробности');
 close.onclick=()=>{characterBrowseOpen=false;detail.closest('.character-table-browser')?.classList.remove('detail-open');};
 head.append(label,close);detail.append(head);return detail;
}
const sheetArtControllers=new Map();
const sheetThumbLoaders=new Map();
function fetchSheetThumbnail(assetId,signal,spatial=false){
 const query=new URLSearchParams({session:credentials.session});
 if(spatial){query.set('scene',state.scene.id);query.set('spatial','1');if(state.visionAssetKey)query.set('visionKey',state.visionAssetKey);}
 return diagnosticFetch(`/api/asset/${encodeURIComponent(assetId)}/media-thumb.png?${query}`,{headers:campaignHeaders(),signal,cache:spatial?'no-store':'default'}).then(r=>{if(!r.ok)throw Error('Изображение недоступно');return r.blob();});
}
function releaseSheetThumbs(scope){sheetThumbLoaders.get(scope)?.destroy();sheetThumbLoaders.delete(scope);}
function sheetThumbnail(assetId,scope,entry,fallback='effect.modifier'){
 const icon=document.createElement('span');icon.className='character-table-icon';
 icon.append(tagIcon(entry,fallback));
 if(!assetId)return icon;
 let loader=sheetThumbLoaders.get(scope);if(!loader){loader=new ViewportPreviews(fetchSheetThumbnail);sheetThumbLoaders.set(scope,loader);}
 const img=document.createElement('img');img.alt='';img.decoding='async';img.draggable=false;
 img.onload=()=>img.classList.add('loaded');img.onerror=()=>img.classList.remove('loaded');icon.append(img);loader.observe(img,assetId);return icon;
}
const inventoryDrawer=document.createElement('aside');
inventoryDrawer.className='character-item-drawer';inventoryDrawer.hidden=true;
let inventoryDrawerHeight=null,inventoryDrawerItemKey='',inventoryDrawerMaxHeight=0;
inventoryDrawer.setAttribute('aria-label','Просмотр предмета');
document.body.append(inventoryDrawer);
function closeInventoryDrawer(){
 const wasOpen=!inventoryDrawer.hidden;
 sheetArtControllers.get('item')?.abort();releaseSheetThumbs('drawer');inventoryDrawer.replaceChildren();
 characterBrowseOpen=false;inventoryDrawer.hidden=true;inventoryDrawer.style.height='';inventoryDrawer.classList.remove('dragging');inventoryDrawerHeight=null;inventoryDrawerItemKey='';
 if(wasOpen)actionProgressPanel.render();
}
function positionInventoryDrawer(){
 const panel=characterPanel.closest('.inspector')||characterPanel,rect=panel.getBoundingClientRect();
 const left=Math.max(8,rect.left+6);
 const width=Math.max(0,Math.min(rect.width-12,window.innerWidth-left-8));
 if(!width){closeInventoryDrawer();return;}
 inventoryDrawer.style.left=`${left}px`;inventoryDrawer.style.width=`${width}px`;
 inventoryDrawer.style.bottom=`${Math.max(8,window.innerHeight-Math.min(rect.bottom,window.innerHeight)+8)}px`;
 const bottom=Math.max(8,window.innerHeight-Math.min(rect.bottom,window.innerHeight)+8);
 inventoryDrawerMaxHeight=Math.max(0,window.innerHeight-bottom-Math.max(8,rect.top+8));
 if(inventoryDrawerMaxHeight<80){closeInventoryDrawer();return;}
 inventoryDrawer.style.maxHeight=`${inventoryDrawerMaxHeight}px`;
 inventoryDrawer.style.height=inventoryDrawerHeight===null?'':`${Math.min(inventoryDrawerHeight,inventoryDrawerMaxHeight)}px`;
}
window.addEventListener('resize',()=>{if(!inventoryDrawer.hidden)positionInventoryDrawer();});
 if(typeof ResizeObserver==='function')new ResizeObserver(()=>{if(!inventoryDrawer.hidden)positionInventoryDrawer();}).observe(characterPanel.closest('.inspector')||characterPanel);
document.addEventListener('pointerdown',event=>{
 if(!inventoryDrawer.hidden&&!mediaLibrary.picker&&!objectPresentation.dialog.open&&!inventoryCreator.isOpen()&&!inventoryDrawer.contains(event.target)&&!event.target.closest('#characterInventoryBrowse, .media-picker-dialog, .scene-object-image-dialog, .character-item-create-dialog'))closeInventoryDrawer();
});
function inventoryFieldLabel(name){
 const aliases={state:'Состояние',notes:'Заметки'};
 const text=aliases[name]||String(name).replaceAll('_',' ');
 return text.charAt(0).toLocaleUpperCase('ru')+text.slice(1);
}
function renderInventoryFieldTree(container,tree){
 for(const field of tree.fields){
  const row=document.createElement('div');row.className='character-item-field';
  const label=document.createElement('span');label.textContent=inventoryFieldLabel(field.name);
  const value=document.createElement('strong');value.textContent=field.value;
  row.append(label,value);container.append(row);
 }
 for(const group of tree.groups.values()){
  const fold=document.createElement('details');fold.className='character-item-field-group';fold.open=true;
  const head=document.createElement('summary');head.textContent=inventoryFieldLabel(group.name);fold.append(head);
  const content=document.createElement('div');content.className='character-item-field-contents';
  renderInventoryFieldTree(content,group);fold.append(content);container.append(fold);
 }
}
function bindInventoryDrawerSwipe(surface){
 let startY=null,dragId=null,startHeight=0,previousHeight=null;
 surface.addEventListener('pointerdown',event=>{
  if(event.button!==0||startY!==null||event.target.closest('button'))return;
  startY=event.clientY;dragId=event.pointerId;startHeight=inventoryDrawer.getBoundingClientRect().height;previousHeight=inventoryDrawerHeight;surface.setPointerCapture(event.pointerId);
  inventoryDrawer.classList.add('dragging');
 });
 surface.addEventListener('pointermove',event=>{
  if(event.pointerId!==dragId||startY===null)return;
  inventoryDrawerHeight=Math.max(0,Math.min(inventoryDrawerMaxHeight,startHeight+startY-event.clientY));
  inventoryDrawer.style.height=`${inventoryDrawerHeight}px`;
 });
 const finish=event=>{
  if(event.pointerId!==dragId||startY===null)return;
  const moved=event.clientY!==startY;startY=null;dragId=null;
  inventoryDrawer.classList.remove('dragging');
  if(event.type==='pointercancel'||!moved){inventoryDrawerHeight=previousHeight;positionInventoryDrawer();return;}
  if(inventoryDrawerHeight!==null&&inventoryDrawerHeight<80)closeInventoryDrawer();else positionInventoryDrawer();
 };
 surface.addEventListener('pointerup',finish);surface.addEventListener('pointercancel',finish);
 surface.addEventListener('lostpointercapture',event=>{if(event.pointerId===dragId&&startY!==null){startY=null;dragId=null;inventoryDrawer.classList.remove('dragging');}});
}
function makeInventoryDrawerHandle(){
 const handle=document.createElement('div');handle.className='character-item-drawer-handle';
 handle.setAttribute('aria-label','Потяните вверх или вниз, чтобы изменить высоту карточки');
 const bar=document.createElement('span');handle.append(bar);bindInventoryDrawerSwipe(handle);
 return handle;
}


function renderSheetArtwork(slot,snapshot,kind,id,entry,editItem){
 const assetId=entry?.artworkAssetId;
 sheetArtControllers.get(kind)?.abort();const controller=new AbortController();sheetArtControllers.set(kind,controller);
 const canEdit=isEditorView()&&snapshot.permissions?.manage&&(kind==='effect'||!!editItem);
 slot.classList.toggle('icon-only',!assetId);
 const art=document.createElement('button');art.type='button';art.className='character-artwork-preview subtle';art.title=assetId?'Просмотреть артворк':'Выбрать артворк';art.setAttribute('aria-label',art.title);
 const edit=editItem|| (async()=>{if(!isEditorView()||!snapshot.permissions?.manage)return;try{const picked=await mediaLibrary.openPicker({title:'Артворк эффекта',variant:'artwork.png'});if(picked?.asset&&isEditorView()&&snapshot.characterId===sheetSnapshot()?.characterId)await mediaRequest('/sheet-artwork',{kind,id,assetId:picked.asset.id});}catch(e){toast(e.message);}});
 art.onclick=()=>assetId?objectPresentation.showImage({asset:{id:assetId,representationVersion:'raster-v3-shared-png-tile512'},sheet:true}):edit();
 art.append(tagIcon(entry,kind==='item'?'item.gear':'effect.modifier'));if(!assetId)art.disabled=!canEdit;
 slot.append(art);
 if(assetId){slot.classList.add('has-artwork');fetchSheetThumbnail(assetId,controller.signal).then(async blob=>{if(controller.signal.aborted||!art.isConnected)return;const img=document.createElement('img'),url=URL.createObjectURL(blob);try{img.src=url;await img.decode();if(!controller.signal.aborted&&art.isConnected)art.replaceChildren(img);}finally{URL.revokeObjectURL(url);}}).catch(()=>{});
  if(canEdit){const controls=document.createElement('div');controls.className='character-artwork-controls';
   const change=document.createElement('button');change.type='button';change.className='subtle';change.textContent='✎';change.title=editItem?'Редактировать изображение шаблона':'Заменить артворк';change.setAttribute('aria-label',change.title);change.onclick=edit;
   controls.append(change);
   if(kind==='effect'){const clear=document.createElement('button');clear.type='button';clear.className='subtle';clear.innerHTML='<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 6h18M9 6V3h6v3m4 0-1 15H6L5 6m5 4v7m4-7v7"/></svg>';clear.title='Убрать артворк';clear.setAttribute('aria-label',clear.title);clear.onclick=()=>mediaRequest('/sheet-artwork',{kind,id,assetId:''}).catch(e=>toast(e.message));controls.append(clear);}
   slot.append(controls);}}
}
function renderItemResourceSummary(snapshot,itemId){
 const resources=itemResourceEntries(snapshot,itemId);
 const stack=itemStacks(snapshot).byItem.get(itemId);
 if(stack){
  const equipped=stack.items.filter(entry=>entry.equipped).length;
  resources.unshift({name:'Количество',value:equipped&&equipped<stack.items.length?`${stack.items.length} · надето ${equipped}`:stack.items.length});
 }
 const group=document.createElement('span');group.className='character-item-resource-summary';group.hidden=!resources.length;
 for(const resource of resources){const entry=document.createElement('span');entry.className='character-item-resource-entry';const name=document.createElement('span');name.textContent=resource.name+': ';const value=document.createElement('strong');value.textContent=resource.value;entry.append(name,value);group.append(entry);}
 return group;
}
function moveInventoryItem(snapshot,actor,itemMove,fields){
 const current=sheetSnapshot();
 if(!state||!current||current.characterId!==snapshot.characterId||actionActorToken(current)?.id!==actor.id||state.playerPreview||characterEditSession)return toast('Выберите токен и откройте его инвентарь.');
 if(outbox?.data.queue.some(cmd=>cmd.type==='characterItemMove'&&cmd.characterId===snapshot.characterId))return toast('Дождитесь завершения переноса.');
 queueCommand('characterItemMove',{characterId:snapshot.characterId,tokenId:actor.id,itemMove,sceneId:state.scene.id,previewRevision:state.previewRevision||0,...fields});
}
function inventoryMoveControls(snapshot,item){
 const group=document.createElement('div');group.className='inventory-move';
 if(snapshot.presetMode||characterEditSession||state?.playerPreview||!snapshot.permissions?.edit)return group;
 const actor=actionActorToken(snapshot),ready=actor&&actor.floorId===currentFloorID;
 const note=text=>{const el=document.createElement('small');el.className='muted';el.textContent=text;group.append(el);};
 const button=(label,fn)=>{
  const b=document.createElement('button');b.type='button';b.className='subtle';b.textContent=label;b.disabled=!ready;b.onclick=fn;group.append(b);return b;
 };
 const drop=item&&button('На землю',()=>moveInventoryItem(snapshot,actor,'drop',{itemId:item.id}));
 // Enumerate only loaded, visible candidates on explicit request. The
 // server checks both endpoints again against their actual positions.
 const pick=button(item?'Передать…':'Подобрать…',()=>{
  const origin=actionActorToken(snapshot);
  if(!origin||origin.id!==actor.id)return toast('Выберите токен заново.');
  const list=document.createElement('select');
  list.setAttribute('aria-label',item?'Кому передать':'Предмет на земле');
  const options=[];
  for(const entry of Object.values((item?state.tokens:state.elements)||{})){
   if(entry.floorId!==origin.floorId||entry.opacity<=0)continue;
   if(item?!entry.characterInstanceId||entry.characterInstanceId===snapshot.characterId||!canMove(entry):!entry.interaction?.pickup||!entry.visible)continue;
   const t=entry.transform,x=item?entry.x:t.x+t.width/2,y=item?entry.y:t.y+t.height/2;
   const distance=Math.hypot(origin.x-x,origin.y-y);
   if(distance>origin.size+(item?entry.size/2:0))continue;
   const name=item?entry.name||state.characterDisplays?.[entry.characterInstanceId]?.name||'Персонаж':entry.name;
   options.push({id:entry.id,name,x,y,distance});
  }
  if(!options.length)return toast(item?'Нет другого подконтрольного персонажа рядом. Для другого игрока положите предмет на землю.':'Подойдите к предмету на земле и повторите подбор.');
  const seen=new Set(),duplicates=new Set();
  for(const row of options){if(seen.has(row.name))duplicates.add(row.name);seen.add(row.name);}
  for(const row of options.sort((a,b)=>a.distance-b.distance)){
   const label=duplicates.has(row.name)?`${list.length+1}. ${row.name} · ${Math.round(row.x)}, ${Math.round(row.y)}`:row.name;
   list.add(new Option(label,row.id));
  }
  pick.hidden=true;if(drop)drop.hidden=true;group.append(list);
  const submit=button(item?'Передать':'Подобрать',()=>item?moveInventoryItem(snapshot,actor,'give',{itemId:item.id,targetTokenId:list.value}):moveInventoryItem(snapshot,actor,'take',{element:{id:list.value}}));
  const cancel=button('Отмена',()=>{list.remove();submit.remove();cancel.remove();if(drop)drop.hidden=false;pick.hidden=false;pick.focus();});
  list.onchange=()=>{list.title=list.selectedOptions[0].text;};list.onchange();
  list.focus();
 });
 if(!ready)note('Для переноса выберите свой токен на текущем этаже.');
 else if(item)note('Передаётся одна вещь. Получатель надевает её сам.'+(isEditorView()?'':' Для другого игрока оставьте вещь на земле.'));
 return group;
}
function characterSelectInventory(snapshot,id,open=true){
 characterBrowseItem=id;characterBrowseOpen=open;
 for(const row of $('characterInventoryBrowse')?.querySelectorAll('.character-table-row[data-inventory-id]')||[])row.setAttribute('aria-selected',String(row.dataset.inventoryId===id));
 if(!open){closeInventoryDrawer();return;}
 const item=(snapshot.instance.inventory||[]).find(item=>item.id===id);
 if(!item){closeInventoryDrawer();return;}
 const itemKey=`${snapshot.characterId}/${item.id}`;
 const sameItem=inventoryDrawerItemKey===itemKey;
 if(!sameItem){inventoryDrawerHeight=null;inventoryDrawerItemKey=itemKey;}
 const lastScroll=inventoryDrawer.hidden||!sameItem?0:inventoryDrawer.scrollTop;
 releaseSheetThumbs('drawer');inventoryDrawer.replaceChildren(makeInventoryDrawerHandle());
 const top=document.createElement('div');top.className='character-item-drawer-top';
 const title=document.createElement('strong');title.textContent=snapshot.itemNames?.[item.id]||item.objectId;
 const close=document.createElement('button');close.type='button';close.className='subtle character-item-drawer-close';close.textContent='×';close.setAttribute('aria-label','Закрыть карточку');close.onclick=closeInventoryDrawer;
 top.append(title,close);bindInventoryDrawerSwipe(top);inventoryDrawer.append(top);
 const intro=document.createElement('div');intro.className='character-item-intro';
 const editItem=!snapshot.presetMode&&isEditorView()&&snapshot.permissions?.manage&&!characterEditSession?()=>inventoryCreator.open(snapshot.characterId,item):null;
 const art=document.createElement('div');art.className='character-item-square-art';renderSheetArtwork(art,snapshot,'item',item.objectId,snapshot.itemDetails?.[item.id],editItem);
 const about=document.createElement('div');about.className='character-item-about';
 const equipment=document.createElement('div');equipment.className='character-item-equipment';equipment.append(equipmentSwitch(snapshot,item));about.append(equipment);
 const description=document.createElement('p');description.textContent=snapshot.itemDetails?.[item.id]?.description||'Описание предмета не задано.';about.append(description);
 if(editItem){const edit=document.createElement('button');edit.type='button';edit.className='subtle character-item-template-edit';edit.textContent='Редактировать шаблон';edit.onclick=editItem;about.append(edit);}
 if(snapshot.presetMode&&characterEditSession){const remove=document.createElement('button');remove.type='button';remove.className='subtle';remove.textContent='Убрать предмет';remove.onclick=()=>{const d=characterEditSession;if(!d?.presetBase)return;d.inventory=d.inventory.filter(x=>x.id!==item.id);closeInventoryDrawer();renderCharacterPanel();};about.append(remove);}
 intro.append(art,about);inventoryDrawer.append(intro,inventoryMoveControls(snapshot,item));
 const resources=renderItemResourceSummary(snapshot,item.id);
 if(!resources.hidden){const heading=document.createElement('h3');heading.textContent='Ресурсы предмета';inventoryDrawer.append(heading,resources);}
 const fields=nonResourceInventoryFields(snapshot,item.id);
 if(fields.length){const heading=document.createElement('h3');heading.textContent='Свойства';inventoryDrawer.append(heading);
  const group=document.createElement('div');group.className='character-item-properties';renderInventoryFieldTree(group,nestInventoryFields(fields));inventoryDrawer.append(group);}
 const itemEffects=snapshot.itemDetails?.[item.id]?.effects||[];
 if(itemEffects.length){
  const effectsHeading=document.createElement('h3');effectsHeading.textContent='Эффекты предмета';inventoryDrawer.append(effectsHeading);
  const effectList=document.createElement('div');effectList.className='character-item-effects';
  for(const effect of itemEffects)effectList.append(renderEffectCard(effect,entry=>openEffectReference(sheetSnapshot()||snapshot,entry),snapshot,id=>sheetThumbnail(id,'drawer',effect),detailedRules()));
  inventoryDrawer.append(effectList);
 }
 const choices=itemActionsForInventory(snapshot,item.id);
 if(choices.length){
  const heading=document.createElement('h3');heading.textContent='Действия предмета';inventoryDrawer.append(heading);
  const actions=document.createElement('div');actions.className='character-item-actions';
  for(const choice of choices)actions.append(renderActionChoiceCard(snapshot,choice,item));
  inventoryDrawer.append(actions);
  if(!item.equipped){const note=document.createElement('p');note.className='character-item-hint';note.textContent='Экипируйте предмет, чтобы использовать его действия.';inventoryDrawer.append(note);}
 }
 inventoryDrawer.hidden=false;positionInventoryDrawer();inventoryDrawer.scrollTop=lastScroll;actionProgressPanel.render();
}

function updateInventoryVisibility(){
 const host=$('characterInventoryBrowse');if(!host)return;
 let matches=0;
 for(const row of host.querySelectorAll('.character-table-row[data-inventory-id]')){
  const matchesFilter=characterInventoryFilter==='all'||(characterInventoryFilter==='equipped'?row.dataset.equipped==='true':row.dataset.equipped==='false');
  row.hidden=!matchesFilter;if(matchesFilter)matches++;
 }
 const empty=host.querySelector('.character-table-empty');if(empty)empty.hidden=matches>0;
}
function renderCharacterInventory(snapshot,matchedItems=null){
 const host=$('characterInventoryBrowse');if(!host)return;
 host.replaceChildren();
 const matches=matchedItems&&new Set(matchedItems.map(item=>item.id));
 const stacks=itemStacks(snapshot).order.filter(stack=>!matches||stack.items.some(item=>matches.has(item.id)));
 const items=stacks.map(stack=>stack.item);
 if(!matchedItems){
  if(characterBrowseItem&&!items.some(item=>item.id===characterBrowseItem)){
   characterBrowseItem='';closeInventoryDrawer();
  }
  if(!characterBrowseItem&&items.length)characterBrowseItem=items[0].id;
  const bar=document.createElement('div');bar.className='character-table-toolbar';
  const filters=document.createElement('div');filters.className='character-table-filters';
  for(const [id,label] of [['all','Все'],['equipped','Экипировано'],['stored','Остальные']]){
   const button=document.createElement('button');button.className='subtle';button.type='button';button.textContent=label;button.setAttribute('aria-pressed',String(characterInventoryFilter===id));button.onclick=()=>{characterInventoryFilter=id;for(const b of filters.children)b.setAttribute('aria-pressed',String(b===button));updateInventoryVisibility();};filters.append(button);
  }
  bar.append(filters,inventoryMoveControls(snapshot));host.append(bar);
  if(inventoryMoveNotice?.characterId===snapshot.characterId&&inventoryMoveNotice.until>Date.now()){
   const status=document.createElement('small');status.className='inventory-move-status muted';status.setAttribute('role','status');
   status.textContent=inventoryMoveNotice.message;host.append(status);
  }
 }
 const header=document.createElement('div');header.className='character-table-head character-inventory-head';for(const title of ['ПРЕДМЕТ','ЭКИПИРОВКА']){const label=document.createElement('span');label.textContent=title;header.append(label);}
 host.append(header);
 for(const item of items){
  const name=snapshot.itemNames?.[item.id]||item.objectId;
  const row=document.createElement('div');row.className='character-table-row character-inventory-row';row.dataset.inventoryId=item.id;row.dataset.equipped=String(!!item.equipped);row.setAttribute('aria-selected',String(item.id===characterBrowseItem));
  const pick=document.createElement('button');pick.type='button';pick.className='character-table-pick';pick.append(sheetThumbnail(snapshot.itemDetails?.[item.id]?.artworkAssetId,'list',snapshot.itemDetails?.[item.id],'item.gear'));
  const text=document.createElement('span'),strong=document.createElement('strong'),small=document.createElement('small');strong.textContent=name;small.textContent=item.objectId;text.append(strong);if(detailedRules()||name===item.objectId) {if(name!==item.objectId||detailedRules())text.append(small);}text.append(renderItemResourceSummary(snapshot,item.id));pick.append(text);pick.title=`Осмотреть: ${name}`;pick.onclick=()=>characterSelectInventory(editSnapshot(sheetSnapshot()||snapshot),item.id);row.append(pick);
  row.append(equipmentSwitch(snapshot,item));
  host.append(row);
 }
 const empty=document.createElement('p');empty.className='character-table-empty muted';empty.textContent=items.length?'Ничего не найдено.':'Инвентарь пуст.';empty.hidden=!!matchedItems;host.append(empty);
 if(!matchedItems){updateInventoryVisibility();characterSelectInventory(snapshot,characterBrowseItem,characterBrowseOpen);}
 else if(!inventoryDrawer.hidden){if(items.some(item=>item.id===characterBrowseItem))characterSelectInventory(snapshot,characterBrowseItem,true);else closeInventoryDrawer();}
}
// The fourth tab is a read-only view of the same effects already exposed by
// inventory item details. Filtering is client-side; state is refreshed by the
// existing character watch whenever equipment or direct grants change.
async function openPresetEffectPicker(){
 if(!presetSheetState||!isEditorView())return;
 if(!characterEditSession)openCharacterEdit();
 const d=characterEditSession;if(!d?.presetBase)return;
 try{
  const definitions=await loadDefinitions(),catalog=definitions.objectCatalog;
  if(d!==characterEditSession)return;
  const dialog=document.createElement('dialog');dialog.className='character-item-create-dialog';
  const title=document.createElement('h3');title.textContent='Постоянный эффект';
  const search=document.createElement('input');search.type='search';search.placeholder='Поиск эффекта';
  const list=document.createElement('div');list.className='item-create-grant-items';
  const entries=(catalog?.effects||[]).filter(e=>{const f=catalogDefinitionFields({v04:definitions.effective?.effects?.[e.id]});return !d.effectIds.includes(e.id)&&f.kind!=='periodic'&&e.application.includes('character');});
  const render=()=>{releaseSheetThumbs('preset-effects');list.replaceChildren();for(const e of entries.filter(e=>`${e.name} ${e.id}`.toLowerCase().includes(search.value.toLowerCase()))){const b=document.createElement('button');b.type='button';b.className='subtle wide effect-choice';b.append(sheetThumbnail(e.artworkAssetId,'preset-effects',e),document.createTextNode(e.name||e.id));b.onclick=()=>{if(d===characterEditSession){d.effectIds.push(e.id);dialog.close();renderCharacterPanel();}};list.append(b);}};
  search.oninput=render;render();const close=document.createElement('button');close.type='button';close.className='subtle';close.textContent='Отмена';close.onclick=()=>dialog.close();dialog.append(title,search,list,close);document.body.append(dialog);dialog.addEventListener('close',()=>{releaseSheetThumbs('preset-effects');dialog.remove();scheduleCharacterEdit();},{once:true});dialog.showModal();
 }catch(error){toast(error.message);}
}
function renderCharacterEffects(snapshot,previousSection=null,matchedEffects=null){
 // Keep already loaded thumbnails on countdown/forecast updates. The old
 // section is replaced synchronously; unobserve only thumbnails left behind.
 const previousCards=new Map();
 if(previousSection){for(const card of previousSection.querySelectorAll('.character-effect-row[data-effect-key]'))previousCards.set(card.dataset.effectKey,card);}
 else if(!matchedEffects)releaseSheetThumbs('list');
 const section=document.createElement('section');section.className='character-section character-effects-section';
 const all=matchedEffects??characterEffectsFromSnapshot(snapshot);
 const filters=document.createElement('div');filters.className='character-effects-filters';
 if(!matchedEffects){
  const counts=effectCounts(all);
  const head=document.createElement('div');head.className='character-effects-header';
  const title=document.createElement('h3');title.textContent=snapshot.presetMode?'Постоянные эффекты':'Наложенные эффекты';
  const subtitle=document.createElement('p');subtitle.textContent='Источники, формулы и состояния конкретного персонажа';head.append(title,subtitle);
  const options=[['active','Действуют и условные',counts.active+counts.conditional],['inactive','Не действуют',counts.inactive]];
  for(const [value,label,total] of options){const button=document.createElement('button');button.type='button';button.dataset.effectFilter=value;
   button.append(document.createTextNode(label),document.createElement('strong'));button.lastElementChild.textContent=total;
   button.onclick=()=>{characterEffectFilter=value;update();};filters.append(button);}
  head.append(filters);section.append(head);
  if(snapshot.presetMode&&snapshot.permissions?.manage){const add=document.createElement('button');add.type='button';add.className='subtle';add.textContent='＋ Постоянный эффект';add.onclick=()=>openPresetEffectPicker();section.append(add);}

 }
 const rows=[];const buckets=[];
 for(const [kind,label] of [['timed','Временные эффекты'],['permanent','Постоянные эффекты'],['item','От предметов'],['character','Назначены персонажу']]){
  const entries=all.filter(entry=>entry.sourceKind===kind);
  if(!entries.length)continue;
  const group=document.createElement('section');group.className='character-effects-group';
  const heading=document.createElement('h4');heading.textContent=`${label} · ${entries.length}`;
  const listing=document.createElement('div');listing.className='character-effects-list';
  for(const effect of entries){
   const key=effectKey(effect),previous=previousCards.get(key),asset=effect.artworkAssetId||'';
   const card=renderEffectRow(effect,entry=>openEffectReference(sheetSnapshot()||snapshot,entry),snapshot,id=>{
    const existing=previous?.dataset.artworkAssetId===asset&&previous.dataset.primaryTag===(effect.primaryTag||'')?previous.querySelector('.character-table-icon'):null;
    return existing||sheetThumbnail(id,'list',effect);
   },detailedRules());
   card.dataset.effectKey=key;card.dataset.artworkAssetId=asset;card.dataset.primaryTag=effect.primaryTag||'';
   let row=card;
   if((!snapshot.presetMode&&(kind==='timed'||kind==='permanent')&&!effect.area||snapshot.presetMode&&kind==='character'&&characterEditSession)&&snapshot.permissions?.manage&&isEditorView()){
    row=document.createElement('div');row.className='character-effect-row-actions';
    const remove=document.createElement('button');remove.type='button';remove.className='subtle character-effect-remove';remove.textContent='Снять';
    remove.setAttribute('aria-label',`Снять эффект «${effect.name}»`);
    remove.onclick=()=>{if(snapshot.presetMode){const d=characterEditSession;if(d?.presetBase){d.effectIds=d.effectIds.filter(id=>id!==effectDefinitionId(effect).replace(/^effect\./,''));renderCharacterPanel();}}else queueCommand('characterTimedEffectRemove',{characterId:snapshot.characterId,timedEffectId:effect.id});};
    row.append(card,remove);
   }
   listing.append(row);rows.push({row,effect});
  }
  group.append(heading,listing);buckets.push({group,entries});
 }
 const empty=document.createElement('p');empty.className='muted character-effects-empty';empty.textContent=all.length?'По заданным фильтрам эффектов нет.':'У персонажа пока нет эффектов.';
 const update=()=>{
  let visible=0;
  for(const item of rows){const shown=(matchedEffects!==null||effectMatches(item.effect,'',characterEffectFilter));item.row.hidden=!shown;if(shown)visible++;}
  for(const bucket of buckets)bucket.group.hidden=!bucket.entries.some(entry=>(matchedEffects!==null||effectMatches(entry,'',characterEffectFilter)));
  empty.hidden=visible>0;
  for(const button of filters.children){button.setAttribute('aria-pressed',String(button.dataset.effectFilter===characterEffectFilter));}
 };
 section.append(...buckets.map(bucket=>bucket.group),empty);update();
 if(previousSection){const loader=sheetThumbLoaders.get('list');for(const img of previousSection.querySelectorAll('.character-table-icon img'))loader?.unobserve(img);}
 return section;
}

function renderActionFormula(preview){
 const row=document.createElement('span');row.className='character-formula character-formula-compact';
 if(!preview){const unknown=document.createElement('span');unknown.className='muted';unknown.textContent='Без броска';row.append(unknown);return row;}
 if(!preview.parts?.length){const unknown=document.createElement('span');unknown.className='muted';unknown.textContent='Расчёт при выполнении';row.append(unknown);}
 for(const [index,part] of (preview.parts||[]).entries()){
  if(index||part.sign==='-'){const sign=document.createElement('span');sign.className='character-formula-sign';sign.textContent=part.sign==='-'?'−':'+';row.append(sign);}
  const chip=document.createElement('span');chip.className='character-formula-part';
  const name=document.createElement('span');const derived=part.label.includes(' · ');name.textContent=derived?part.label.split(' · ')[0]:part.label;if(derived){const tip=detailedRules()?part.label.replace(/ · bonus$/i,' · бонус'):name.textContent;chip.title=tip;chip.setAttribute('aria-label',tip);}if(/^\d*d\d+$/i.test(part.label))chip.classList.add('character-formula-die');chip.append(name);
  if(part.value){const value=document.createElement('strong');value.textContent=part.value;chip.append(value);}
  row.append(chip);
 }
 if(preview.notes?.length){const warn=document.createElement('span');warn.className='character-formula-uncertain';warn.textContent='Частично';warn.title=detailedRules()?preview.notes.join(' · '):'Некоторые значения определяются при выполнении';row.append(warn);}
 return row;
}
function canInspectAction(snapshot){
 return detailedRules()&&!!snapshot;
}
function characterSelectAction(snapshot,id,open=true){
 characterBrowseAction=id;characterBrowseOpen=open;
 const action=snapshot.actions?.[id],detail=characterInspectorFrame(action?.name||id||'Действие',snapshot.actionGroups?.[id]||action?.group||'Действия');if(!detail)return;
 detail.closest('.character-table-browser')?.classList.toggle('detail-open',open);
 for(const row of $('characterLayoutContent').querySelectorAll('.character-action-card[data-action-id]'))row.setAttribute('aria-selected',String(row.dataset.actionId===id));
 if(!action)return;
 const desc=document.createElement('p');desc.className='character-table-full-description';desc.textContent=action.description||'Описание действия отсутствует.';detail.append(desc);
}
function actionActorToken(snapshot){
 return [navigationToken(selected),navigationToken(state?.activeTokenId)].find(t=>t?.characterInstanceId===snapshot.characterId&&canMove(t));
}
function refreshActionModeProjection(characterId){
 // Pending visual updates already carry newer values and must stay ordered.
 if(characterWatch.characterId===characterId&&characterWatch.snapshot&&!characterWatch.queue.length)characterWatch.resync();
}
function objectActionMenuItems(element){
 if(!isSceneObject(element))return [];
 const snapshot=characterWatch.snapshot,actor=snapshot&&actionActorToken(snapshot),scene=objectContext();
 if(!actor||directSheetID||presetSheetState||!previewActionAllowed(state,actor.id,previewSwitchPending,pendingActiveSwitch)||sheetEdit)return [['Выберите персонажа',()=>{},true]];
 if(element.interaction?.pickup&&!state.playerPreview)return [[`Подобрать · ${element.name}`,()=>moveInventoryItem(snapshot,actor,'take',{element:{id:element.id}})]];
 const choices=objectActionChoices(snapshot,element,actionPreviewForSource,catalogDefinitionFields,state?.spatialActionsEnabled);
 return choices.length?choices.map(choice=>[choice.label,()=>{const current=characterWatch.snapshot,target=state?.elements?.[element.id]||state?.elementCatalog?.[element.id];if(scene!==objectContext()||current?.characterId!==snapshot.characterId||!actionActorToken(current)||!objectActionChoices(current,target,actionPreviewForSource,catalogDefinitionFields,state?.spatialActionsEnabled).some(c=>!c.disabled&&c.source.actionId===choice.source.actionId&&(c.source.sourceId||'')===(choice.source.sourceId||'')&&(c.mode?.id||'')===(choice.mode?.id||'')))return toast('Действие больше недоступно');executeRulesetActionChoice(current,choice.source,choice.mode,undefined,element.id);},choice.disabled]):[['Нет доступных действий',()=>{},true]];
}
function doorActionMenuItems(door){
 const snapshot=characterWatch.snapshot,actor=snapshot&&actionActorToken(snapshot),items=[];
 if(!actor||directSheetID||presetSheetState||sheetEdit||!previewActionAllowed(state,actor.id,previewSwitchPending,pendingActiveSwitch))return [['Выберите персонажа',()=>{},true]];
 for(const source of snapshot.effective?.actionSources||[]){const id=source.actionId;if(snapshot.actionSelectors?.[id]!=='select(door)')continue;const name=snapshot.actions?.[id]?.name||id,preview=actionPreviewForSource(snapshot,id,source.sourceId),fields=catalogDefinitionFields(snapshot.actions?.[id]);const modes=preview?.modes||[];if(fields.modes||modes.length){for(const mode of modes){
  const blocked=mode.requirement&&actionStartBlocked(snapshot,null,{mode,dynamicSpatial:state?.spatialActionsEnabled&&fields.spatial!==false&&!fields.ignore_spatial});
  items.push([`${name} · ${mode.name||mode.id}${blocked?' — '+mode.requirement:''}`,()=>executeRulesetActionChoice(snapshot,source,mode,undefined,undefined,door),mode.applicable===false||!!blocked]);
 }}else items.push([name,()=>executeRulesetActionChoice(snapshot,source,undefined,undefined,undefined,door),false]);}
 return items.length?items:[['Нет доступных действий',()=>{},true]];
}
function actionCardsChanged(before,after){
 if(before?.active!==after?.active||before?.inCombat!==after?.inCombat)return !!document.querySelector('.character-source-roll');
 return (!!before?.maneuver!==!!after?.maneuver||!sameVisibleData(before?.preparations||[],after?.preparations||[]))&&!!document.querySelector('.character-source-roll[data-prepared-action]');
}
function preparationUnavailable(actor){
 const initiative=state?.initiative;
 if(!actor||!initiative?.inCombat||state?.playerPreview||initiative.active!==actor.id)return 'Подготовка доступна только в свой ход';
 if(initiative.maneuver)return 'Сначала завершите ожидающее действие';
 if(combatTokenError(state,actor))return combatTokenError(state,actor);
 if(initiative.preparations?.some(p=>p.tokenId===actor.id))return 'У персонажа уже есть подготовка';
 return '';
}
function reactionSettings(snapshot,choice,rule,actor,unequipped){
 const names={manual:'Вручную',ask:'Спрашивать',auto:'Автоматически'};
 const modes=rule.policies||['manual','ask'],base=rule.policy||'manual';
 const saved=snapshot.instance?.reactionPolicies?.[choice.actionId+'|'+(choice.sourceId||'')]?.mode;
 const editable=modes.length>1&&actor&&!unequipped&&!state?.playerPreview&&snapshot.permissions?.edit;
 const control=document.createElement(editable?'details':'small');control.className='reaction-policy';
 const label='Реакция · '+names[saved||base]+(saved?' · личная':' · по правилу');
 if(!editable){
  control.textContent=label+(modes.length>1&&!actor?' · выберите токен':'');
  return control;
 }
 const title=document.createElement('summary');title.textContent=label;
 const select=document.createElement('select');select.setAttribute('aria-label','Режим реакции · '+snapshot.actions[choice.actionId].name);
 select.append(new Option('По правилу · '+names[base],''));
 for(const mode of modes)select.append(new Option(names[mode],mode));
 select.value=saved||'';
 select.onchange=()=>{
  const mode=select.value;select.value=saved||'';
  queueCommand('characterReactionSet',{characterId:snapshot.characterId,sceneId:state.scene.id,reactionPolicy:{actionId:choice.actionId,sourceId:choice.sourceId||'',tokenId:actor.id,mode}});
 };
 const hint=document.createElement('small');
 hint.textContent='Для следующих событий. '+(rule.trigger==='check'?(rule.early?'Заявка до броска доступна в HUD во всех режимах. ':''):rule.trigger==='before_exit'?(rule.only?'Срабатывает только по событию. ':'Для ручного ответа согласуйте момент до выхода с ГМ. '):'Подготовьте действие отдельно. ')+(modes.includes('ask')?'На ответ '+(rule.timeout||8)+' с. ':'')+(rule.strategy==='higher'?'Автоматически остаётся большая грань.':'');
 control.append(title,select,hint);return control;
}
function startReactionPreparation(snapshot,choice,mode,rule){
 const actor=actionActorToken(snapshot),reason=preparationUnavailable(actor);
 if(reason){toast(reason);return;}
 const sceneId=state.scene.id,turnId=state.initiative.turnId,action={characterId:snapshot.characterId,actionId:choice.actionId,sourceId:choice.sourceId||'',modeId:mode?.id||'',actorTokenId:actor.id};
 const fields=catalogDefinitionFields(snapshot.actions?.[choice.actionId]);
 const quotes=actionPreviewForSource(snapshot,choice.actionId,choice.sourceId)?.reactionQuotes;
 const executionOverride=!fields.modes&&Object.hasOwn(snapshot.combatCostOverrides||{},choice.actionId)?'по настройкам кампании':undefined;
 if(fields.modes&&!mode?.id){toast('Выберите способ исполнения');return;}
 const origin={x:actor.x,y:actor.y,floorId:actor.floorId,heading:actor.lookAngle||0};
 const submit=(id,chosen)=>{
  const current=navigationToken(actor.id);
  if(id!==state?.scene.id||state.initiative?.turnId!==turnId||preparationUnavailable(current)||!current||current.characterInstanceId!==snapshot.characterId||rule.trigger!=='defend'&&(current.floorId!==origin.floorId||current.x!==origin.x||current.y!==origin.y||(current.lookAngle||0)!==origin.heading)){toast('Условия подготовки изменились. Подготовьте действие заново.');return false;}
  if(outbox?.data.queue.some(c=>c.type==='prepareReaction'&&c.preparation?.request?.actorTokenId===actor.id))return false;
  return queueCommand('prepareReaction',{sceneId,previewRevision:state.previewRevision||0,preparation:{request:action,turnId,radius:rule.trigger==='defend'?0:chosen.radius}});
 };
 actionTargetPicker.close('replaced');
 if(rule.trigger==='defend'){submit(sceneId,action);return;}
 const metersPerUnit=settingsOf(state).calibration?.metersPerUnit,maximum=Number(rule.radius),minimum=Number(rule.min_radius??rule.radius),angle=Number(rule.angle??360);
 if(actor.floorId!==currentFloorID||!preparationRadius(origin,null,metersPerUnit,maximum,minimum)){toast('Выберите токен на текущем этаже и проверьте масштаб сцены');return;}
 mapTools.deactivate();
 actionTargetPicker.open(sceneId,action,'select(point)',{preparation:{name:snapshot.actions?.[choice.actionId]?.name||choice.actionId,origin,metersPerUnit,maximum,minimum,angle,turnId,rule,quotes,scale:localActionTargeting(snapshot,fields,choice.sourceId,snapshot.actionSelectors?.[choice.actionId],state).rangeMeters,statDefinitions:snapshot.statDefinitions,reserve:!!rule.reserve_cost,executionOverride,registryRevision:snapshot.registryRevision,combatSettingsRevision:snapshot.combatSettingsRevision},submit});canvas.focus();
}
function turnPromptHint(fields){
 if(fields.turn_order)return 'Бросок доступен в карточке инициативы перед началом цикла';
 if(!fields.turn_prompt)return '';
 if(fields.turn_prompt==='reminder'&&!isEditorView())return 'Решение отмечает ГМ';
 return state?.initiative?.inCombat?'Ответ в карточке начала хода':'';
}
function chooseMovingArea(sceneId,action,selector,targeting,actor){
 const rule=targeting.movement;
 const areas=(state.areas||[]).filter(a=>!a.paused&&a.controller===actor?.id&&a.floorId===currentFloorID&&'action.'+a.actionId===rule.area);
 if(!areas.length)return toast('У персонажа нет доступной области на этом этаже');
 const pick=area=>{
  actionTargetPicker.open(sceneId,{...action,areaId:area.id,areaRevision:area.geometryRevision||0},selector,
   {...targeting,areaColor:area.color,radiusMeters:area.radiusMeters,movement:{...rule,center:{...area.center,floorId:area.floorId},
    controller:actor.name,distanceLabel:formatMovement(rule.distance_m*1000,settingsOf(state))}});
  canvas.focus();
 };
 mapTools.deactivate();
 if(areas.length===1)return pick(areas[0]);
 actionTargetPicker.open(sceneId,action,selector,{modeName:'Укажите центр нужной области',submit:(_,chosen)=>{
  const distance=a=>Math.hypot(a.center.x-chosen.point.x,a.center.y-chosen.point.y);
  areas.sort((a,b)=>distance(a)-distance(b));
  const tied=areas.filter(a=>distance(a)===distance(areas[0]));
  queueMicrotask(()=>{
   if(tied.length===1)return pick(tied[0]);
   closeTokenContextMenu();
   for(const [i,a] of tied.entries()){
    const b=document.createElement('button');b.type='button';b.textContent=(a.name||'Область')+' №'+(i+1)+' · '+a.radiusMeters+' м';
    b.style.borderLeft='5px solid '+a.color;b.onclick=()=>{closeTokenContextMenu();pick(a);};tokenContextMenu.append(b);
   }
   Object.assign(tokenContextMenu.style,{left:'10px',top:'20vh'});tokenContextMenu.hidden=false;
  });
  return true;
 }});
 canvas.focus();
}
function openActionTargetPicker(sceneId,action,selector,targeting,preview,modeName,firstRollId,door){
 const areaNeedsSize=selector==='select(point)'&&targeting.areaForm&&targeting.radiusMeters==null;
 const admission=preview?.targetAdmission||areaNeedsSize?++nextActionAdmission:undefined;
 targeting.rangeChecked=preview?.targetRangeChecked;
 if(admission&&targeting.spatial&&selector==='select(character)')targeting.onAdmissions=()=>targetRecheck(sceneId,action);
 const submit=firstRollId?(sceneId,chosen)=>enqueueAction(sceneId,chosen,firstRollId):undefined;
 mapTools.deactivate();
 if(!actionTargetPicker.open(sceneId,action,selector,{...targeting,required:!!preview?.staged||!!action.turnId,modeName,submit,admission}))return;
 if(admission&&!send({type:'actionTargets',sceneId,seq:admission,action})){
  actionTargetPicker.close('send_failed');toast('Действие недоступно');return;
 }
 if(door&&selector==='select(door)')actionTargetPicker.chooseDoor(door);else canvas.focus();
}
function useTurnOption(option,turnId,turnVersion,firstRollId){
 const v=state?.initiative;
 if(v?.turnId!==turnId||v?.window?.version!==turnVersion)return toast('Ход уже изменился');
 const {characterId,actionId,actorTokenId,modeId,sourceId,selector,movement,rangeMeters,name}=option;
 const sceneId=state.scene.id,actor=navigationToken(actorTokenId);
 const action={characterId,actionId,actorTokenId,modeId,sourceId,turnId,turnVersion};
 actionTargetPicker.close('replaced');
 if(!selector?.startsWith('select(')){
  mapTools.deactivate();
  if(!enqueueAction(sceneId,action,firstRollId))toast('Действие недоступно');
  return;
 }
 if(!actor||actor.floorId!==currentFloorID)return toast('Выберите этаж участника');
 if((rangeMeters||movement||selector==='select(point)')&&!(settingsOf(state).calibration?.metersPerUnit>0))return toast('Масштаб сцены не задан');
 const targeting={movement,rangeMeters,spatial:option.spatial,modeName:name};
 if(movement?.area)return chooseMovingArea(sceneId,action,selector,targeting,actor);
 openActionTargetPicker(sceneId,action,selector,targeting,option,name,firstRollId);
}
function executeRulesetActionChoice(snapshot,choice,mode,firstRollId,objectID,door){
 if(snapshot?.presetMode||directSheetID)return;
 const source=choice.sourceId,sceneId=state?.scene.id;
 if(!sceneId||actionGeneration===null){diag('warn','action.not_started',{action:choice.actionId,actor:snapshot.characterId,reason:!sceneId?'scene_unavailable':'generation_unavailable'});toast('Дождитесь подключения к сцене');return;}
 const action={characterId:snapshot.characterId,actionId:choice.actionId,...(source?{sourceId:source}:{}),...(mode?{modeId:mode.id}:{})};
 const fields=catalogDefinitionFields(snapshot.actions?.[choice.actionId]);
 const turnHint=turnPromptHint(fields);
 if(turnHint){toast(turnHint);return;}
 if(fields.reaction?.trigger==='check'){toast('Реакция доступна в карточке подходящей проверки.');return;}
 if(fields.reaction?.only===true){startReactionPreparation(snapshot,choice,mode,fields.reaction);return;}
 const reject=(message,reason)=>{diag('debug','action.not_started',{scene:sceneId,action:choice.actionId,actor:snapshot.characterId,reason});actionTargetPicker.close('local_rejected');toast(message);};
 const actorToken=actionActorToken(snapshot);if(actorToken)action.actorTokenId=actorToken.id;
 if(fields.at){
  const v=state.initiative,option=v?.window?.options?.find(o=>o.actorTokenId===actorToken?.id&&o.actionId===action.actionId&&(o.sourceId||'')===(source||'')&&o.modeId===action.modeId);
  if(!option)return reject('Способность сейчас недоступна. Проверьте подсказки в панели боя.','turn_unavailable');
  return useTurnOption(option,v.turnId,v.window.version,firstRollId);
 }
 if(state.playerPreview&&!actorToken){reject('Выберите персонажа','local_actor_unavailable');return;}
 if(!mode){
  if(Array.isArray(snapshot.effective?.actionSources)&&!snapshot.effective.actionSources.some(option=>option.actionId===choice.actionId&&(option.sourceId||'')===(source||''))){reject('Действие или источник недоступны','local_source_unavailable');return;}
  const combatError=combatTokenError(state,actorToken);if(combatError){reject(combatError,'local_combat_rejected');return;}
  const cost=effectiveCombatCost(snapshot,fields,state,choice.actionId);
  const budgetError=localActionBudgetError(snapshot,{...fields,cost},state.initiative,navigationToken,isEditorView());
  if(budgetError&&!(state.spatialActionsEnabled&&['select(character)','select(object)','select(point)','select(door)'].includes(snapshot.actionSelectors?.[choice.actionId])&&fields.spatial!==false&&!fields.ignore_spatial)){reject(budgetError,'local_budget_rejected');return;}
 }
 const selector=snapshot.actionSelectors[choice.actionId];
 if(selector==='select(character)'||selector==='select(object)'||selector==='select(point)'||selector==='select(door)'){
  const targeting=localActionTargeting(snapshot,fields,source,selector,state);
  if(targeting.spatial&&(!actorToken||actorToken.floorId!==currentFloorID)){reject('Выберите токен исполнителя на текущем этаже','local_actor_unavailable');return;}
  if((fields.range||fields.movement||selector==='select(point)')&&!(settingsOf(state).calibration?.metersPerUnit>0)){reject('Масштаб сцены не задан','local_calibration_missing');return;}
  if(fields.movement?.area)return chooseMovingArea(sceneId,action,selector,targeting,actorToken);
  const actionPreview=actionPreviewForSource(snapshot,choice.actionId,source);
  const staged=!!actionPreview?.staged;
  if($('toast').dataset.rejectedAction===choice.actionId)hideToast();
  if(objectID){if(selector!=='select(object)'||staged||!isSceneObject(state.elements?.[objectID]||state.elementCatalog?.[objectID]))return reject('Действие или объект недоступны','local_target_unavailable');mapTools.deactivate();actionTargetPicker.close('replaced');if(!enqueueAction(sceneId,{...action,target:{elementId:objectID}},firstRollId))toast('Действие недоступно');return;}
  openActionTargetPicker(sceneId,action,selector,targeting,actionPreview,mode?.name,firstRollId,door);
 }else{actionTargetPicker.close('replaced');if(!enqueueAction(sceneId,action,firstRollId))toast('Действие недоступно');}
}
const expandedActionSources=new Map();
installActionHint(message=>toast(message,true));
function renderActionCostChips(output,presentation){
 output.replaceChildren();
 for(const [index,group] of presentation.groups.entries()){
  if(index){const or=document.createElement('span');or.className='character-cost-or';or.textContent='или';output.append(or);}
  const part=document.createElement('span');part.className='character-cost-group';
  for(const entry of group){const chip=document.createElement('span');chip.className='character-cost-chip';chip.classList.toggle('insufficient',!!entry.insufficient);chip.classList.toggle('conditional',!!entry.conditional);chip.textContent=entry.text;part.append(chip);}
  if(part.children.length)output.append(part);
 }
 output.hidden=!output.children.length;
}
function refreshCharacterCombatNotice(snapshot){
 const notice=$('characterCombatNotice'),token=snapshot&&actionActorToken(snapshot),initiative=state?.initiative;
 const block=token?combatTokenError(state,token):'';
 notice.dataset.block=block;
 const reason=token?(block||(initiative?.inCombat&&initiative.active!==token.id?'Вне своего хода доступны реакции и действия с таким разрешением':'')):'';
 notice.textContent=reason;notice.hidden=!reason;
}
function setActionModePrice(output,snapshot,mode,preview,showFree){
 renderActionCostChips(output,actionCostPresentation({mode,preview,snapshot,initiative:state?.initiative,showFree,movementSettings:settingsOf(state)}));
}
function allBlocked(reasons){
 if(!reasons.length||reasons.some(reason=>!reason))return '';
 return reasons.every(reason=>reason===reasons[0])?reasons[0]:'Нет доступных способов выполнения';
}
function renderActionChoiceCard(snapshot,choice,item,chooserOpen=false,fromShortcut=false){
 const inspect=canInspectAction(snapshot)||!!snapshot.actions?.[choice.actionId]?.v04,id=choice.actionId;
 const presentation=itemActionPresentation(snapshot,id,choice.sourceId),name=presentation?.name||snapshot.actions?.[id]?.name||id;
 const shortcuts=!fromShortcut&&inspect&&snapshot.permissions?.edit&&!state?.playerPreview?workspaceMenus?.shortcuts:null;
 const preview=actionPreviewForSource(snapshot,id,choice.sourceId);
 const costFields=catalogDefinitionFields(snapshot.actions?.[id]),rule=costFields.reaction,onlyReaction=rule?.only===true;
 const actor=actionActorToken(snapshot),prepared=rule&&actor&&state?.initiative?.preparations?.find(p=>p.tokenId===actor.id&&p.actionId===id&&(p.sourceId||'')===(choice.sourceId||''));
 const phases=visibleActionPhases(preview?.phases);
 const inlinePhases=inspect&&!onlyReaction&&preview?.phases?.some(phase=>phase.kind!=='target');
 const manual=state?.initiative?.actionRollMode==='manual';
 const unequipped=!!item&&!item.equipped;
 const row=document.createElement(inspect?'div':'button');
 row.className='character-source-roll'+(id.endsWith('.damage')?' damage':'');
 row.dataset.actionId=id;row.dataset.sourceId=choice.sourceId||'';if(rule){row.dataset.preparedAction='true';if(onlyReaction)row.classList.add('reaction-only-card');}
 const heading=document.createElement('span');heading.className='character-source-roll-name';
 const title=document.createElement('span');title.textContent=name;heading.append(title);
 const content=document.createElement(inspect?'button':'span');content.className='character-source-roll-content';
 content.append(heading);
 const description=presentation?.description||costFields.description;
 if(rule?.trigger==='before_exit'){
  const note=document.createElement('small');note.className='muted';
  note.textContent='При выходе цели из зоны · без подготовки'+(onlyReaction?' · только по событию':' · нажмите для ручного применения');
  content.append(note);
 }
 if(costFields.range&&description&&phases.some(hasVariableRollMode)){
  const note=document.createElement('small');note.className='muted';
  const firstSentence=description.split(/(?<=[.!?])\s+/u,1)[0];
  note.textContent=formatRuleDistances(firstSentence,settingsOf(state).unit);
  content.append(note);
 }
 let reference;
 if(inspect){
  reference=document.createElement('button');reference.type='button';reference.className='action-reference-trigger action-reference-info';
  reference.setAttribute('aria-label',`Открыть инспектор действия «${name}»`);reference.title='Правила действия';
  reference.innerHTML='<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M12 11v6m0-10v1"/></svg>';
  reference.onclick=()=>openActionReference(sheetSnapshot()||snapshot,id,choice.sourceId||'');
 }
 const turnHint=turnPromptHint(costFields);
 if(turnHint){
  const info=document.createElement('div');info.className='character-source-roll-content';
  const note=document.createElement('small');note.className='muted';note.textContent=turnHint;
  info.append(heading,note);row.append(info);if(reference)row.append(reference);
  return row;
 }
 if(rule?.trigger==='before_exit'&&onlyReaction){
  const info=document.createElement('div');info.className='character-source-roll-content';
  info.append(...content.childNodes);row.append(info);
  if(reference)row.append(reference);
  row.append(reactionSettings(snapshot,choice,rule,actor,unequipped));
  return row;
 }
 if(rule?.trigger==='check'){
  const info=document.createElement('div');info.className='character-source-roll-content';
  const note=document.createElement('small');note.className='muted';
  const price=Object.entries(costFields.cost||{}).map(([id,n])=>n+' '+(snapshot.statDefinitions?.[id]?.name||id)).join(', ');
  row.blockedStats=Object.keys(costFields.cost||{});
  const timing=rule.effect==='reduce'?'В карточке броска до списания ресурса':rule.effect==='reply'?'Ответ после итога в карточке боя':'До итога в карточке боя';
  const reason=unequipped?'Нужно экипировать предмет':Object.entries(costFields.cost||{}).some(([id,n])=>snapshot.effective?.resources?.[id]?.current?.value<n)?'Недостаточно ресурса':rule.targets==='recipient'?timing:'В бою можно помочь вне своего хода через HUD';
  note.textContent=price+' · '+reason;note.title=description||'';
  info.append(heading,note);row.append(info);
  if(reference)row.append(reference);
  row.append(reactionSettings(snapshot,choice,rule,actor,unequipped));
  return row;
 }
 const summary=knownActionFormula(preview);
 if(onlyReaction){/* The reaction card renders its own projected result. */}
 else if(phases.length===1){const total=document.createElement('strong');total.className='character-source-roll-total';total.textContent=phaseFormula(phases[0]);if(total.textContent)content.append(total);}
 else if(!phases.length&&preview?.named?.length){for(const named of preview.named){const known=knownActionFormula(named),text=known?.text||shortActionFormula(named);const line=document.createElement('span');line.className='character-action-preview-head';const label=document.createElement('small');label.textContent=({attack:'Попадание',damage:'Урон'})[named.label]||named.label;const value=document.createElement('strong');value.textContent=text?(known?.partial?'≈ ':'')+text:'При выполнении';line.append(label,value);content.append(line);}}
 else if(!phases.length&&summary){
  const headline=document.createElement('span');headline.className='character-action-preview-head';
  const total=document.createElement('strong');total.className='character-source-roll-total';total.textContent=(summary.partial?'≈ ':'')+summary.text;headline.append(total);
  content.append(headline);
 }
 const dynamicSpatial=state?.spatialActionsEnabled&&['select(character)','select(object)','select(point)','select(door)'].includes(snapshot.actionSelectors?.[id])&&costFields.spatial!==false&&!costFields.ignore_spatial;
 const reactionQuotes=preview?.reactionQuotes||[];
 const preparationModes=rule?preparationModesFor(preview):[];
 const modes=onlyReaction?preparationModes:selectableActionModes(preview);
 const hasModes=!!(preview?.modes?.length||costFields.modes);
 const formula=onlyReaction?null:renderActionFormula(preview?.formula||preview?.parts?.length?preview:undefined);
 if(formula&&!preview?.parts?.length&&preview?.formula)formula.textContent=preview.formula;
 const initiative=state?.initiative;
 const combatReason=combatTokenError(state,actor);
 const status=state?.characterDisplays?.[snapshot.characterId]?.combatStatus;
 const missingMode=hasModes&&!modes.length?(preview?.modes?(status?.block&&status.label||'Условия действия не выполнены'):'Уточняется доступность действия'):'';
 const prepContext=rule?preparationUnavailable(actor):'';
 const prepModeReason=mode=>preparationBlock(snapshot,reactionQuotes,mode,rule.reserve_cost);
 const prepReasons=preparationModes.map(prepModeReason);
 const reasons=onlyReaction?prepReasons:modes.map(mode=>modeStartReason(snapshot,mode,initiative,dynamicSpatial&&!status?.block,navigationToken,isEditorView(),costFields.off_turn===true));
 const prepCostReason=rule&&!reactionQuotes.length?localActionBudgetError(snapshot,{cost:rule.prepare_cost,cost_scope:'always'},initiative,navigationToken,isEditorView()):'';
 const prepBlock=prepContext||prepCostReason;
 let prepareReason=prepBlock;
 if(rule&&!prepareReason){
  if(!hasModes)prepareReason=prepModeReason();
  else if(preparationModes.length)prepareReason=allBlocked(prepReasons);
  else prepareReason=missingMode||'Условия подготовки не выполнены';
 }
 let startReason=onlyReaction?prepareReason:combatReason||missingMode||allBlocked(reasons);
 let standaloneCosts,singleModePrice;
 if(!hasModes&&!onlyReaction){
  const declaredCost=effectiveCombatCost(snapshot,costFields,state,id);
  const options=activeActionCostOptions(snapshot,{...costFields,cost:declaredCost},state?.initiative);
  const costs=document.createElement('span');costs.className='character-costs';
  if(options?.length){
   row.priceOptions=options;
   row.priceReason=fixedPriceReason(snapshot,options,initiative,navigationToken,isEditorView(),costFields.off_turn===true);
   startReason||=row.priceReason;
  }
  const presentation=actionCostPresentation({preview,snapshot,initiative:state?.initiative,options,declaredCost,movementSettings:settingsOf(state)});
  renderActionCostChips(costs,presentation);
  if(!costs.hidden)standaloneCosts=costs;
 }
 if(summary)formula?.querySelector('.character-formula-uncertain')?.remove();
 if(!onlyReaction&&!phases.length&&!preview?.named?.length)content.append(formula);
 if(rule&&rule.trigger!=='before_exit'){
  const compact=document.createElement('span');compact.className='reaction-card-summary';
  const scale=rule.trigger==='defend'?null:localActionTargeting(snapshot,costFields,choice.sourceId,snapshot.actionSelectors?.[id],state).rangeMeters;
  row.refreshReactionCard=()=>{
   const pending=actionTargetPicker.request;
   const selecting=pending?.preparation&&pending.action.characterId===snapshot.characterId&&pending.action.actionId===id&&(pending.action.sourceId||'')===(choice.sourceId||'');
   renderReactionCard(compact,{heading:onlyReaction?heading:null,rule:{...rule,policy:snapshot.instance?.reactionPolicies?.[id+'|'+(choice.sourceId||'')]?.mode||rule.policy},quotes:reactionQuotes,preview,modeID:selecting?pending.action.modeId:preparationModes.length===1?preparationModes[0].id:'',radius:selecting?pending.preparation.selectedRadius??null:prepared?.radius??null,statDefinitions:snapshot.statDefinitions,scale,executionOverride:!costFields.modes&&Object.hasOwn(snapshot.combatCostOverrides||{},id)?'По настройкам кампании':undefined});
  };
  row.refreshReactionCard();content.append(compact);
 }
 if(standaloneCosts)content.append(standaloneCosts);
 const execute=inspect?content:row;
 const source=choice.sourceId?snapshot.itemNames?.[choice.sourceId]||choice.sourceId:'';
 execute.type='button';
 const accessReason=snapshot.presetMode||directSheetID?'Выберите персонажа на сцене':
  unequipped?'Сначала экипируйте предмет':!snapshot.permissions?.edit?'Нет прав на выполнение действия':
  !previewActionAllowed(state,actor?.id,previewSwitchPending,pendingActiveSwitch)?'Выберите активного персонажа':
  sheetEdit?'Завершите редактирование персонажа':'';
 const unavailable=!!accessReason,startBlocked=!!startReason;
 const blockReason=accessReason||startReason;
 // A resource can change while its server quote still says "unavailable".
 // Track only costs that can affect the explanation shown for this row.
 if(!accessReason&&(startBlocked||prepareReason||reasons.some(Boolean)||prepReasons.some(Boolean))){
  const ids=new Set();
  for(const mode of modes){
   const quote=initiative?.inCombat?mode.combat:mode.outsideCombat;
   if(quote?.available===false)for(const cost of quote.costs||[])ids.add(cost.statId);
  }
  for(const q of reactionQuotes)if(q.preparation?.available===false)for(const cost of q.preparation.costs||[])ids.add(cost.statId);
  if(ids.size)row.blockedStats=[...ids];
 }
 execute.setAttribute('aria-label',`${onlyReaction?'Подготовить':'Выполнить'} ${name}${source?` · ${source}`:''}`);
 const modePrice=mode=>{
  const line=document.createElement('span');line.className='character-mode-summary';
  const label=document.createElement('span');label.className='character-mode-name';label.textContent=mode.name;
  const price=document.createElement('span');price.className='character-mode-price character-costs';price.dataset.modeId=mode.id;
  setActionModePrice(price,snapshot,mode,preview,modes.length>1);if(modes.length>1)line.append(label);line.append(price);return line;
 };
 let chooser,showChooser,firstRollId,resumeRoll,executeLocked=false;
 function setExecutionLock(locked,reason){
  executeLocked=locked;
  // A native disabled button can swallow drag events from the action title.
  execute.disabled=locked&&!shortcuts;
  if(shortcuts)execute.tabIndex=locked?-1:0;
  setActionBlock(execute,reason);
  if(locked&&shortcuts)execute.setAttribute('aria-disabled','true');
 }
 if(shortcuts)execute.addEventListener('click',event=>{
  if(!executeLocked)return;
  event.preventDefault();event.stopImmediatePropagation();
 },true);
 const applyStartState=disabled=>{
  setExecutionLock(disabled&&!blockReason,blockReason);
  for(const button of chooser?.querySelectorAll('button')||[])button.disabled=disabled&&!button.hasAttribute('aria-disabled');
 };
 const initialPhaseId=!onlyReaction&&manual&&phases[0]?.kind==='roll'?phases[0].id:undefined;
 const start=(mode,phaseId)=>{
  if(hasModes&&!mode){
   refreshActionModeProjection(snapshot.characterId);
   toast(missingMode||'Действие недоступно');return;
  }
  executeRulesetActionChoice(sheetSnapshot()||snapshot,choice,mode,phaseId);
 };
 if(!unequipped&&hasModes){
  if(modes.length===1){
   if(!onlyReaction){
    singleModePrice=modePrice(modes[0]);
    content.append(singleModePrice);
   }
  }
  else if(modes.length>1){
   const label=document.createElement('small');label.className='character-mode-prompt';label.textContent='Выбрать способ';content.append(label);
   chooser=document.createElement('div');chooser.className='character-mode-choices';chooser.setAttribute('role','group');chooser.setAttribute('aria-label',`Способы выполнения · ${name}`);
   showChooser=(open,focus=false)=>{
    chooser.hidden=!open;execute.setAttribute('aria-expanded',String(open));
    if(focus)(open?chooser.querySelector('button:not(:disabled,[aria-disabled])'):execute)?.focus();
   };
   showChooser(chooserOpen||unavailable||startBlocked);
   for(const [index,mode] of modes.entries()){
    const option=document.createElement('button');option.type='button';option.dataset.modeId=mode.id;
    const reason=accessReason||(onlyReaction?prepBlock:combatReason)||reasons[index];
    if(reason)setActionBlock(option,reason);
    if(onlyReaction)option.textContent=mode.name;else option.append(modePrice(mode));
    option.onclick=()=>{showChooser(false,true);start(mode,firstRollId);firstRollId=undefined;};
    chooser.append(option);
   }
   execute.setAttribute('aria-label',`Выбрать способ ${onlyReaction?'подготовки':''} · ${name}${source?` · ${source}`:''}`);
   execute.onclick=()=>{if(resumeRoll){resumeRoll();return;}firstRollId=initialPhaseId;showChooser(chooser.hidden,true);};
   row.addEventListener('keydown',event=>{if(event.key==='Escape'&&!chooser.hidden&&!executeLocked&&!blockReason){event.stopPropagation();showChooser(false,true);}});
  }
 }
 applyStartState(unavailable);
 if(!unavailable){
  if(!startBlocked)row.classList.add('is-runnable');
  if(!chooser)execute.onclick=()=>{if(resumeRoll)resumeRoll();else start(modes[0],initialPhaseId);};
 }
 if(inspect)row.onclick=event=>{if(!event.target.closest('button,select,input,textarea,a,[data-action-phases]')||(!manual&&!event.target.closest('button,select,input,textarea,a')&&event.target.closest('.action-phase-strip')))execute.click();};
 row.append(content);if(reference)row.append(reference);
 if(chooser)row.append(chooser);
 if(rule&&rule.trigger!=='before_exit'&&inspect){
  if(prepared){
   const status=document.createElement('small');status.textContent='Подготовлено · ожидание события';content.append(status);
   const cancel=document.createElement('button');cancel.type='button';cancel.textContent='Отменить подготовку';cancel.disabled=!prepared.canCancel||actionProgressPanel.isPending(prepared.id);
   cancel.onclick=()=>{if(!actionProgressPanel.isPending(prepared.id)&&actionProgressPanel.cancelPreparation(state.scene.id,prepared.id))cancel.disabled=true;};row.append(cancel);
  }else if(!onlyReaction&&!unavailable){
   const tools=document.createElement('div');tools.className='character-mode-choices';
   const mode=document.createElement('select');mode.setAttribute('aria-label','Способ реакции');
   for(const [index,m] of preparationModes.entries()){
    const o=document.createElement('option');o.value=m.id;o.disabled=!!prepReasons[index];
    o.textContent=m.name;mode.append(o);
   }
   if(preparationModes.length>1){
    mode.disabled=!!prepareReason;
    tools.append(mode);
   }
   const button=document.createElement('button');button.type='button';button.textContent='Подготовить';
   if(prepareReason)setActionBlock(button,prepareReason);
   button.onclick=()=>startReactionPreparation(sheetSnapshot()||snapshot,choice,preparationModes.find(m=>m.id===mode.value),rule);tools.append(button);row.append(tools);
  }
 }
 if(inlinePhases){
  const slot=document.createElement('div');slot.className='character-action-phases';
  actionProgressPanel.attach(slot,{characterId:snapshot.characterId,actionId:id,sourceId:choice.sourceId||'',phases:preview.phases,disabled:unavailable,startBlocked,blockReason,manual,
   start:phase=>{
    const phaseId=phase.kind==='roll'?phase.id:undefined;
    if(chooser){firstRollId=phaseId;showChooser(true,true);}else start(modes[0],phaseId);
   },setStartingDisabled:applyStartState,
   setHeaderRoll:(resume,pending,progress)=>{
    resumeRoll=resume;
    if(progress)setExecutionLock(!resume||pending,'');
    if(chooser&&(progress||startBlocked))showChooser(!progress);
    row.classList.toggle('is-runnable',!execute.disabled&&!execute.hasAttribute('aria-disabled'));
    const price=standaloneCosts||singleModePrice;
    if(startBlocked&&price)price.hidden=!!progress;
   }});
  row.append(slot);
 }
 if(rule?.policies||rule?.policy)row.append(reactionSettings(snapshot,choice,rule,actor,unequipped));
 if(fromShortcut){
  row.actionTrigger=execute;row.actionModeChooser=chooser;
 }else shortcuts?.bind(row,snapshot,choice,heading);
 return row;
}
function renderActionSourceIcon(detail,loadArtwork=true){
 const icon=sheetThumbnail(loadArtwork?detail?.artworkAssetId:undefined,'list',detail,'item.gear');
 icon.classList.add('character-source-icon');
 return icon;
}
function renderSourceActionGroup(snapshot,group,{searchMode=false,dragPreview=false}={}){
 const item=group.sourceId?(snapshot.instance?.inventory||[]).find(row=>row.id===group.sourceId):null;
 const first=group.choices[0];
 if(!group.sourceId){const card=renderActionChoiceCard(snapshot,first,null);if(characterEditSession?.actionIds.includes(first.actionId))card.append(editRemoveButton(first.actionId,'action'));return card;}
 const label=item?snapshot.itemNames?.[item.id]||item.objectId:snapshot.actions?.[first.actionId]?.name||first.actionId;
 const stack=item&&itemStacks(snapshot).byItem.get(item.id);
 const key=`${snapshot.characterId}:${stack?'object:'+stack.objectId:group.sourceId||first.actionId}`;
 const open=searchMode||expandedActionSources.get(key)!==false;
 const root=document.createElement('section');root.className='character-source-item';root.dataset.itemSourceId=group.sourceId;
 const head=document.createElement('div');head.className='character-source-heading';
 const toggle=document.createElement('button');toggle.type='button';toggle.className='character-source-toggle';toggle.setAttribute('aria-expanded',String(open));toggle.setAttribute('aria-label',`${label}: ${open?'свернуть':'развернуть'}`);
 const icon=renderActionSourceIcon(snapshot.itemDetails?.[group.sourceId],!dragPreview);
 const title=document.createElement('strong');title.className='character-source-name';title.textContent=label;
 const chevron=document.createElement('span');chevron.className='character-source-chevron';chevron.textContent='⌄';
 const summary=document.createElement('span');summary.className='character-source-summary';summary.append(title);
 if(item)summary.append(renderItemResourceSummary(snapshot,item.id));
 toggle.append(icon,summary,chevron);
 const body=document.createElement('div');body.className='character-source-body';body.hidden=!open;
 toggle.onclick=()=>{const expanded=body.hidden;body.hidden=!expanded;toggle.setAttribute('aria-expanded',String(expanded));toggle.setAttribute('aria-label',`${label}: ${expanded?'свернуть':'развернуть'}`);if(!searchMode)expandedActionSources.set(key,expanded);actionProgressPanel.render();};
 head.append(toggle);
 if(item&&!item.equipped){const badge=document.createElement('span');badge.className='character-source-equipped off';badge.textContent='Не экипирован';head.append(badge);}
 root.append(head);
 for(const choice of group.choices){
  const source=stack&&choice.sourceId!==item.id?stack.items.find(row=>row.id===choice.sourceId):item;
  const card=renderActionChoiceCard(snapshot,choice,source);
  if(snapshot.presetMode&&!item&&characterEditSession?.actionIds.includes(choice.actionId))card.append(editRemoveButton(choice.actionId,'action'));
  body.append(card);
 }
 root.append(body);return root;
}
function sheetActionIDs(snapshot){
 const direct=snapshot.effective?.actionIds||[];
 const choices=[...(snapshot.effective?.actionSources||[]),...(snapshot.inactiveActionSources||[])];
 return [...new Set([...(characterEditSession?direct:[]),...choices.filter(option=>Object.hasOwn(snapshot.actionSelectors||{},option.actionId)).map(option=>option.actionId)])];
}
function renderActionNote(snapshot,actionID,action=snapshot.actions?.[actionID],previews=actionFormulaPreviews(snapshot,actionID)){
 const note=document.createElement('div');note.className='character-action-note';
 if(action?.v04){const known=knownActionFormula(previews[0]);if(known){const headline=document.createElement('strong');headline.className='character-action-preview-headline';headline.textContent=known.text+(known.partial?' · Частично':'');note.append(headline);}note.append(renderActionFormula(previews[0]));if(previews.length>1){const more=document.createElement('small');more.textContent=`Ещё источников: ${previews.length-1}`;note.append(more);}}
 else {note.textContent=action?.description||'Описание отсутствует';note.title=action?.description||'';}
 return note;
}
function renderCharacterActions(snapshot,visibleKeys=null){
 const container=$('characterActions'),removal=$('characterActionRemoveList');container.replaceChildren();removal.replaceChildren();
 const inspect=canInspectAction(snapshot);
 const ids=sheetActionIDs(snapshot).sort((a,b)=>(snapshot.actions?.[a]?.name||a).localeCompare(snapshot.actions?.[b]?.name||b)||a.localeCompare(b));
 for(const actionID of ids){
  if(visibleKeys&&!visibleKeys.has(`action:${actionID}`))continue;
  const action=snapshot.actions?.[actionID],row=document.createElement('section');
  row.className='character-action-card character-action-table-row';row.dataset.sheetItem=`action:${actionID}`;row.dataset.actionId=actionID;
  row.setAttribute('aria-selected',String(characterBrowseAction===actionID));
  const main=document.createElement('div');main.className='character-action-main';
  const title=document.createElement(inspect||action?.v04?'button':'span');title.className='character-action-pick';title.textContent=action?.name||actionID;
  if(inspect||action?.v04){
   title.type='button';
   if(action?.v04){title.classList.add('action-reference-trigger');title.onclick=()=>openActionReference(sheetSnapshot()||snapshot,actionID);}
   else title.onclick=()=>characterSelectAction(sheetSnapshot()||snapshot,actionID);
  }
  main.append(title);
  const group=snapshot.actionGroups?.[actionID]||action?.group||'';
  if(group){const breadcrumb=document.createElement('small');breadcrumb.className='muted';breadcrumb.textContent=group;main.append(breadcrumb);}
  row.append(main);
  const previews=actionFormulaPreviews(snapshot,actionID);
  const note=renderActionNote(snapshot,actionID,action,previews);
  row.append(note);
  const controls=document.createElement('div');controls.className='character-action-buttons';
  if(characterEditSession?.actionIds.includes(actionID))controls.append(editRemoveButton(actionID,'action'));
  row.append(controls);
  container.append(row);
  if(!characterEditSession&&snapshot.permissions?.manage&&isEditorView()){
   const removeRow=document.createElement('div');removeRow.className='character-action-remove';const name=document.createElement('span');name.textContent=action?.name||actionID;
   const remove=document.createElement('button');remove.type='button';remove.className='danger';remove.textContent='Убрать';
   remove.onclick=()=>confirmMechanicalEdit(snapshot)&&queueConfigured('characterActionRemove',{characterId:snapshot.characterId,actionId:actionID},1);
   removeRow.append(name,remove);removal.append(removeRow);
  }
 }
 if(!ids.length)container.textContent='Нет действий.';
 const effective=new Set(ids),available=characterCatalog.actions.filter(action=>!effective.has(action.id));fillCatalogSelect($('characterActionAdd'),available,characterCatalog.loading.has('actions')?'Загрузка…':'Выберите действие');const manage=snapshot.permissions?.manage&&isEditorView();$('characterActionManage').hidden=true;$('characterActionAddButton').disabled=!$('characterActionAdd').value;$('characterActionMore').hidden=!manage||!characterCatalog.next.actions;$('characterActionMore').disabled=characterCatalog.loading.has('actions');
}
let characterActiveTab='',characterSettingsOpen=false,characterMechanicsOpen=false,characterDisplayedID='';
let characterEditSession=null,playerCharacterDraft=null,characterEditTimer=null;
const actionDependenciesDialog=document.createElement('dialog');actionDependenciesDialog.className='action-dependencies-dialog';
actionDependenciesDialog.innerHTML='<form method="dialog"><h3>Настройка действия</h3><p data-dependencies-intro></p><div data-dependencies-fields></div><p class="muted" data-dependencies-errors hidden></p><div class="action-dependencies-buttons"><button type="button" class="subtle" data-dependencies-skip>Пропустить</button><button type="submit" class="primary" data-dependencies-confirm>Добавить характеристики</button></div></form>';
actionDependenciesDialog.prepend(popupClose(()=>actionDependenciesDialog.close()));document.body.append(actionDependenciesDialog);
actionDependenciesDialog.querySelector('[data-dependencies-skip]').onclick=()=>actionDependenciesDialog.close();
const statCatalogDialog=document.createElement('dialog');statCatalogDialog.className='character-stat-catalog-dialog';
statCatalogDialog.innerHTML=`
 <div class="character-stat-catalog-head"><h2>Добавить персонажу</h2><button type="button" class="character-stat-catalog-close" aria-label="Закрыть каталог" title="Закрыть">×</button></div>
 <div class="character-stat-catalog-tabs" role="tablist"><button type="button" data-catalog-tab="existing" class="active">Существующие</button><button type="button" data-catalog-tab="new">Новый</button></div>
 <div data-catalog-existing class="character-stat-catalog-layout">
  <div class="character-stat-catalog-left"><div class="character-stat-catalog-types"><button type="button" data-catalog-kind="stat" class="active">Статы</button><button type="button" data-catalog-kind="action">Действия</button></div>
   <input data-catalog-query type="search" placeholder="Поиск по названию или ID" aria-label="Поиск по каталогу" autocomplete="off"><div data-catalog-list class="character-stat-catalog-list" role="listbox"></div></div>
  <div data-catalog-detail class="character-stat-catalog-detail"></div>
 </div>
 <div data-catalog-new class="character-stat-catalog-unavailable" hidden><h3>Новый стат</h3><p>Создание нового определения будет добавлено в следующем этапе. Пока можно назначать существующие статы и действия.</p></div>`;
document.body.append(statCatalogDialog);
const catalogState={kind:'stat',selected:'',tab:'existing'};
let catalogCache=null,catalogLimit=90,catalogSearchTimer=null,catalogLastQuery='',catalogLastListKey='';
const catalogEl=selector=>statCatalogDialog.querySelector(selector);
function catalogDefinitions(){return {...(resourceDefinitionRegistry||{}),...(sheetSnapshot()?.statDefinitions||{}),...Object.fromEntries((characterEditSession?.definitions||[]).map(d=>[d.id,d]))};}
function catalogAssigned(){const d=characterEditSession;return new Set([...(Object.keys(d?.stats||{})),...(Object.keys(d?.resourceInitial||{}))]);}
// Show source paths and value references inline, with friendly names on hover.
function appendCatalogFormula(target,formula,definitions,owner){
 const expression=String(formula),pattern=/stat\.[\p{L}\p{N}_]+(?:\.[\p{L}\p{N}_]+)*|\bvalue\b/gu;
 let from=0,match;
 while((match=pattern.exec(expression))){
  if(match.index>from)target.append(document.createTextNode(expression.slice(from,match.index)));
  const ref=document.createElement('span');ref.className='character-stat-catalog-reference';ref.textContent=match[0];
  if(match[0]==='value')ref.title=`${owner?.name||owner?.id||'Характеристика'} · значение текущего стата`;
  else{
   const id=match[0].slice(5),ownerId=Object.keys(definitions||{}).filter(key=>id===key||id.startsWith(key+'.')).sort((a,b)=>b.length-a.length)[0];
   const linked=definitions?.[ownerId];ref.title=linked?`${linked.name||ownerId} (${catalogFullPath(ownerId)})${id!==ownerId?' · '+id.slice(ownerId.length+1):''}`:match[0];
  }
  target.append(ref);from=pattern.lastIndex;
 }
 if(from<expression.length)target.append(document.createTextNode(expression.slice(from)));
}
// The floating inspector uses authoritative server traces and persists edits in
// one atomic, GM-only character command. The hover tooltip is a brief summary.
const characterTracePanel=new CharacterTracePanel({canEdit:snapshot=>isEditorView()&&!!snapshot?.permissions?.manage,save:(snapshot,changes)=>{
 if(!isEditorView()||!snapshot.permissions?.manage||sheetSnapshot()?.characterId!==snapshot.characterId)return false;
 if(characterEditSession&&(characterEditSession.saving||characterEditHasChanges()))return null;
 const current=sheetSnapshot();
 if(current.registryRevision!==snapshot.registryRevision||!sameVisibleData(current.instance,snapshot.instance))return null;
 const result=queueConfigured('characterTraceEdit',{
  characterId:snapshot.characterId,
  traceEdit:{expectedInstance:snapshot.instance,expectedRegistryRevision:snapshot.registryRevision,changes}
 },changes.reduce((mask,c)=>mask|(c.kind==='itemEffect'?2:1),0));
 const receipt=ok=>{
  if(!ok)return null;
  characterPanel.inert=true;
  return {client:outbox.data.client,seq:outbox.data.seq};
 };
 return result instanceof Promise?result.then(receipt):receipt(result);
}});
function openCharacterTrace(snapshot,id,refresh=false){
 if(!canReadStatTrace(snapshot))return false;
 const d=characterEditSession;
 if(characterTracePanel.pending)return false;
 if(d&&characterEditHasChanges()){
  if(refresh)return false;
  if(d.saving||d.invalid.size||d.conflict||d.saveError||!d.name.trim()){toast('Сначала завершите сохранение изменений персонажа');return false;}
  d.afterSave=()=>{if(sheetEdit)openCharacterTrace(sheetSnapshot(),id);};
  saveCharacterEdit();return true;
 }
 if(!snapshot?.traceAvailable)return characterTracePanel.open(snapshot,id);
 const cached=characterWatch.traces.get(id);
 if(cached)return characterTracePanel.open({...snapshot,statTraces:cached},id);
 if(!characterTracePanel.loading(snapshot,id))return false;
 if(!characterWatch.requestTrace(id))characterTracePanel.traceError('Не удалось запросить расчёт.');
 return true;
}
function onCharacterTraceResponse(message){
 if(characterTracePanel.openId!==message.statId||characterTracePanel.snapshot?.characterId!==message.characterId||characterTracePanel.edits.size)return;
 if(message.error){characterTracePanel.traceError(message.error==='stale'?'Ожидание актуального состояния…':message.error==='timeout'?'Сервер не ответил. Откройте инспектор повторно.':'Расчёт недоступен.');return;}
 characterTracePanel.open({...sheetSnapshot(),statTraces:message.statTraces||{}},message.statId);
}
function refreshCharacterTrace(snapshot){
 const panel=characterTracePanel;if(!panel.openId)return;
 if(!snapshot||panel.snapshot?.characterId!==snapshot.characterId||!canReadStatTrace(snapshot)){panel.close(true);return;}
 if(panel.pending||panel.editingInput||panel.edits.size||panel.snapshot?.characterSequence===snapshot.characterSequence&&panel.snapshot?.revision===snapshot.revision)return;
 openCharacterTrace(snapshot,panel.openId,true);
}
const actionReferencePanel=new ActionReferencePanel({detailed:detailedRules,editDefinition:id=>openMechanicEditor('action',id)});
const effectReferencePanel=new EffectReferencePanel({detailed:detailedRules,editDefinition:id=>openMechanicEditor('effect',id),releaseArtwork:()=>sheetArtControllers.get('effect')?.abort(),artwork:(slot,snapshot,effect)=>renderSheetArtwork(slot,snapshot,'effect',effectDefinitionId(effect),effect),openItem:itemID=>{
 const snapshot=sheetSnapshot();if(!snapshot?.instance?.inventory?.some(item=>item.id===itemID))return;
 resetCharacterSearch();characterActiveTab='inventory';renderCharacterPanel();characterSelectInventory(snapshot,itemID);
}});

function actionReferenceGroup(snapshot,id){
 const known=catalogActionEntries(actionDefinitionRegistry||{}).find(row=>row.def.id===id)?.group;
 if(known)return known;
 const name=snapshot.actionGroups?.[id];
 return name?{id:id.slice(0,id.lastIndexOf('.')),name}:null;
}
function openEffectReference(snapshot,effect){
 actionReferencePanel.close();hideStatInspection();
 effectReferencePanel.open(snapshot,effect);
}
function openActionReference(snapshot,id,sourceID=null){
 if(!snapshot)return;
 effectReferencePanel.close();
 const definition=snapshot.actions?.[id]||actionDefinitionRegistry?.[id];
 if(!definition)return;
 hideStatInspection();
 if(inventoryDrawer.hidden){
  characterBrowseOpen=false;$('characterTableInspector')?.closest('.character-table-browser')?.classList.remove('detail-open');
 }
 actionReferencePanel.open(snapshot,definition,actionReferenceGroup(snapshot,id),sourceID);
}
// Read-only stat inspection in both player and GM views.
const statInspectTip=document.createElement('aside');
statInspectTip.className='character-stat-inspection';statInspectTip.hidden=true;
statInspectTip.setAttribute('role','tooltip');document.body.append(statInspectTip);
function hideStatInspection(){statInspectTip.hidden=true;}
function showStatInspection(event,snapshot,id){
 if(!snapshot||statCatalogDialog.open)return;
 const stat=snapshot.effective?.stats?.[id],resource=snapshot.effective?.resources?.[id];
 const definition=snapshot.statDefinitions?.[id]||resourceDefinitionRegistry?.[id]||{};
 const v04=catalogDefinitionFields(definition),fields=snapshot.statFields?.[id];
 statInspectTip.replaceChildren();
 const name=document.createElement('strong');name.className='character-stat-inspection-title';name.textContent=definition.name||v04.name||id;statInspectTip.append(name);
 const kind=document.createElement('span');kind.textContent=definition.kind==='resource'||v04.resource||resource?'Ресурс':'Стат';statInspectTip.append(kind);
 const description=v04.description||fields?.description;
 if(description){const note=document.createElement('p');note.textContent=description;statInspectTip.append(note);}
 const actual=resource?.current?.value??stat?.value;
 if(actual!==undefined){const value=document.createElement('div');value.className='character-stat-inspection-value';value.textContent=`Текущее: ${displayRulesetValue(actual)}`;statInspectTip.append(value);}
 statInspectTip.hidden=false;
 const width=statInspectTip.offsetWidth,height=statInspectTip.offsetHeight;
 const viewportWidth=document.documentElement.clientWidth,viewportHeight=document.documentElement.clientHeight;
 const left=event.clientX+width+18>viewportWidth?event.clientX-width-15:event.clientX+15;
 statInspectTip.style.left=`${Math.max(10,Math.min(left,viewportWidth-width-10))}px`;
 statInspectTip.style.top=`${Math.max(10,Math.min(event.clientY+12,viewportHeight-height-10))}px`;
}
function addStatInspection(node,snapshot,id){
 const editor=isEditorView();
 // An empty title blocks the surrounding layout entry's drag hint.
 if(!editor)node.title='';
 const inspect=event=>showStatInspection(event,sheetSnapshot()||snapshot,id);
 node.addEventListener('pointerenter',inspect);
 node.addEventListener('pointerleave',hideStatInspection);
 if(editor)node.addEventListener('focusin',hideStatInspection);
 else node.addEventListener('pointermove',event=>{if(statInspectTip.hidden)inspect(event);});
}
function catalogDefaultValue(definition){
 const value=definition?.default?.value??catalogDefinitionFields(definition).default;
 if(typeof value==='object'&&value!==null)return value.formula?'Формула: '+value.formula:JSON.stringify(value);
 return value===undefined?'Не задано':displayRulesetValue(value);
}
function prepareCatalogCache(){
 const definitions=catalogDefinitions();
 const index=(items)=>items.map(def=>{
  const derived=catalogDerivedFields(def,sheetSnapshot()?.statFields?.[def.id]?.derived).map(field=>field.name).join(' ');
  const own=Object.keys(catalogDefinitionFields(def)).join(' ');
  return {def,search:`${def.name||''} ${def.id||''} ${derived} ${own}`.toLocaleLowerCase('ru')};
 }).sort((a,b)=>(a.def.name||a.def.id).localeCompare(b.def.name||b.def.id,'ru'));
 const actionEntries=catalogActionEntries(actionDefinitionRegistry||{});
 catalogCache={definitions,stat:index(Object.values(definitions)),action:index(actionEntries.map(row=>row.def)),actionGroups:new Map(actionEntries.map(row=>[row.def.id,row.group]))};
}
function catalogStatValue(definition){
 const val=definition?.default?.value??catalogDefinitionFields(definition).default;
 if(typeof val==='number'||typeof val==='string'&&definition?.type==='string'||typeof val==='boolean')return val;
 return definition?.type==='boolean'?false:definition?.type==='string'?'':0;
}
function renderStatCatalog(){
 if(!statCatalogDialog.open)return;
 if(!catalogCache)prepareCatalogCache();
 const definitions=catalogCache.definitions,assigned=catalogAssigned(),snapshot=sheetSnapshot(),d=characterEditSession;
 const query=catalogEl('[data-catalog-query]').value.trim().toLocaleLowerCase('ru');
 for(const btn of statCatalogDialog.querySelectorAll('[data-catalog-tab]')){btn.classList.toggle('active',btn.dataset.catalogTab===catalogState.tab);btn.setAttribute('aria-selected',String(btn.dataset.catalogTab===catalogState.tab));}
 catalogEl('[data-catalog-existing]').hidden=catalogState.tab!=='existing';catalogEl('[data-catalog-new]').hidden=catalogState.tab!=='new';
 for(const btn of statCatalogDialog.querySelectorAll('[data-catalog-kind]'))btn.classList.toggle('active',btn.dataset.catalogKind===catalogState.kind);
 if(catalogState.tab!=='existing')return;
 const candidates=catalogCache[catalogState.kind];
 const items=candidates.filter(({search})=>search.includes(query)).map(({def})=>def);
 if(!items.some(row=>row.id===catalogState.selected))catalogState.selected=items[0]?.id||'';
 const list=catalogEl('[data-catalog-list]'),listKey=`${catalogState.kind}:${query}:${catalogLimit}`,keepScroll=query===catalogLastQuery?list.scrollTop:0;
 if(listKey!==catalogLastListKey){catalogLastListKey=listKey;catalogLastQuery=query;list.replaceChildren();
 if(!items.length){const empty=document.createElement('p');empty.className='muted';empty.textContent='Ничего не найдено';list.append(empty);}
 for(const def of items.slice(0,catalogLimit)){
  const active=catalogState.selected===def.id,present=catalogState.kind==='stat'?assigned.has(def.id):d?.actionIds.includes(def.id);
  const btn=document.createElement('button');btn.type='button';btn.className='character-stat-catalog-item'+(active?' selected':'');btn.setAttribute('role','option');btn.setAttribute('aria-selected',String(active));
  const title=document.createElement('strong');title.textContent=def.name||def.id;
  const meta=document.createElement('small');meta.textContent=catalogFullPath(def.id,catalogState.kind)+(catalogState.kind==='action'&&catalogCache.actionGroups.get(def.id)?` · группа ${catalogFullPath(catalogCache.actionGroups.get(def.id).id,'action')}`:'')+(present?' · У персонажа':'');
  btn.append(title,meta);btn.dataset.catalogId=def.id;btn.onclick=()=>{catalogState.selected=def.id;renderStatCatalog();};list.append(btn);
 }
 if(items.length>catalogLimit){
  const more=document.createElement('button');more.type='button';more.className='character-stat-catalog-more';more.textContent=`Показать ещё (${items.length-catalogLimit})`;
  more.onclick=()=>{catalogLimit+=90;renderStatCatalog();};list.append(more);
 }
 list.scrollTop=keepScroll;
 }else for(const button of list.querySelectorAll('[data-catalog-id]')){
  const active=button.dataset.catalogId===catalogState.selected;button.classList.toggle('selected',active);button.setAttribute('aria-selected',String(active));
 }
 const detail=catalogEl('[data-catalog-detail]');detail.replaceChildren();detail.classList.toggle('action-reference-catalog',catalogState.kind==='action');
 const def=items.find(row=>row.id===catalogState.selected);if(!def)return;
 if(catalogState.kind==='action'){
  detail.classList.add('action-reference-catalog');
  const group=catalogCache.actionGroups.get(def.id);
  detail.append(renderActionReference(def,group));
  const deps=dependencyStatus(def,editSnapshot(snapshot));
  for(const dependency of deps.missing){const p=document.createElement('p');p.className='character-stat-catalog-dependency';p.textContent=`Необходимо добавить зависимость «${dependency.definition.name||dependency.id}» для работы «${def.name||def.id}».`;detail.append(p);}
  for(const error of deps.errors){const p=document.createElement('p');p.className='character-stat-catalog-dependency';p.textContent=error;detail.append(p);}
  const present=d?.actionIds.includes(def.id);
  const add=document.createElement('button');add.type='button';add.className=present?'subtle':'primary';add.textContent=present?'Убрать у персонажа':'Добавить действие';
  add.onclick=()=>{statCatalogDialog.close();if(present){if(confirm(`Убрать «${def.name||def.id}» у персонажа?`))removeEditItem(def.id,'action');}else assignActionToEdit(def.id);};detail.append(add);return;
 }
 detail.classList.remove('action-reference-catalog');
 const title=document.createElement('h3');title.textContent=def.name||def.id;detail.append(title);
 const technical=document.createElement('p');technical.className='character-stat-catalog-id';technical.textContent=catalogFullPath(def.id,catalogState.kind);detail.append(technical);
 const info=document.createElement('div');info.className='character-stat-catalog-info';detail.append(info);
 const parent=catalogParentPath(def.id);
 if(parent){const group=document.createElement('div');group.className='character-stat-catalog-group';group.append(document.createTextNode('Группа '));const crumb=document.createElement('strong');crumb.textContent=parent;group.append(crumb);detail.insertBefore(group,info);}
 const parsed=catalogDefinitionFields(def);
 const kind=document.createElement('p');kind.className='muted';kind.textContent=`${def.kind==='resource'||parsed.resource?'Ресурс':'Стат'} · ${def.type||parsed.type||'integer'}`;info.append(kind);
 const statDescription=parsed.description||def.description;
 if(statDescription){const description=document.createElement('p');description.className='character-stat-catalog-description';description.textContent=statDescription;info.append(description);}
 const label=document.createElement('div');label.className='character-stat-catalog-default';
 const labelTitle=document.createElement('span');labelTitle.textContent='Default в рулсете';label.append(labelTitle);
 const raw=document.createElement('output');raw.title='Общее определение. Изменение default для всех персонажей пока недоступно.';
 const defaultExpression=def.default?.value??parsed.default;
 if(defaultExpression&&typeof defaultExpression==='object'&&typeof defaultExpression.formula==='string')appendCatalogFormula(raw,defaultExpression.formula,definitions,def);
 else raw.textContent=catalogDefaultValue(def);label.append(raw);info.append(label);
 const allDeps=collectStatDependencies(def.id,definitions,assigned);
 for(const depId of allDeps.needed){const dependency=definitions[depId];const p=document.createElement('p');p.className='character-stat-catalog-dependency';p.textContent=`Необходимо добавить зависимость «${dependency?.name||depId}» для работы «${def.name||def.id}».`;info.append(p);}
 for(const depId of allDeps.missing){const p=document.createElement('p');p.className='character-stat-catalog-dependency';p.textContent=`Недоступно определение зависимости ${depId}`;info.append(p);}
 const fields=snapshot?.statFields?.[def.id]?.derived||[];
 const derived=catalogDerivedFields(def,fields);
 if(derived.length){const header=document.createElement('h4');header.textContent='Производные значения';info.append(header);
  for(const field of derived){
   const row=document.createElement('div');row.className='character-stat-catalog-derived';
   const head=document.createElement('div');head.className='character-stat-catalog-derived-head';
   const name=document.createElement('strong');name.textContent=field.label||field.name;head.append(name);
   const type=document.createElement('span');type.className='character-stat-catalog-derived-type';
   type.textContent=field.type||(field.current!==undefined?(typeof field.current==='number'?(Number.isInteger(field.current)?'integer':'number'):typeof field.current):def.type||parsed.type||'');head.append(type);
   const path=document.createElement('small');path.textContent=catalogFullPath(def.id,'stat')+'.'+field.name;head.append(path);
   if(field.current!==undefined){const value=document.createElement('output');value.textContent=displayRulesetValue(field.current);value.title='Вычисленное значение у персонажа';head.append(value);}
   row.append(head);
   if(field.formula!==undefined){const code=document.createElement('code');appendCatalogFormula(code,field.formula,definitions,def);row.append(code);}
   info.append(row);
  }
 }
 if(d?.presetBase&&def.default==null)return;
 if(assigned.has(def.id)){
  const already=document.createElement('p');already.className='muted';already.textContent='Этот стат уже назначен персонажу.';detail.append(already);
  const remove=document.createElement('button');remove.type='button';remove.className='subtle';remove.textContent=d?.presetBase?'Сбросить переопределение':'Убрать у персонажа';
  if(d?.presetBase)remove.disabled=!Object.hasOwn(d.base.preset.stats||{},def.id)&&JSON.stringify(d.stats[def.id]??d.resourceInitial[def.id])===JSON.stringify(d.presetBase.stats[def.id]??d.presetBase.resourceInitial[def.id]);
  remove.onclick=()=>{statCatalogDialog.close();if(confirm(d?.presetBase?`Сбросить «${def.name||def.id}» к default Ruleset?`:`Убрать «${def.name||def.id}» у персонажа?`))removeEditItem(def.id,'stat');};detail.append(remove);return;
 }
 const current=document.createElement('label');current.className='character-stat-catalog-current';current.textContent='Значение для этого персонажа';
 const input=document.createElement('input');input.type=def.type==='boolean'?'checkbox':def.type==='string'?'text':'number';if(input.type==='number')input.step=def.type==='number'?'any':'1';
 const value=catalogStatValue(def);if(input.type==='checkbox')input.checked=!!value;else input.value=String(value);current.append(input);detail.append(current);
 const add=document.createElement('button');add.type='button';add.className='primary';add.textContent=allDeps.needed.length?`Добавить со всеми зависимостями (${allDeps.needed.length+1})`:'Добавить персонажу';add.disabled=!!allDeps.missing.length;
 add.onclick=()=>{
  if(!characterEditSession||characterEditSession!==d)return;
  try{
   const chosen=statValueFromInput(def.type||'integer',input.value,input.checked);
   const withDeps=[...allDeps.needed,def.id];
   for(const id of withDeps){if(catalogAssigned().has(id))continue;const definition=definitions[id],raw=id===def.id?chosen:statValueFromInput(definition.type||'integer',String(catalogStatValue(definition)),!!catalogStatValue(definition));
    if(definition.kind==='resource'){d.resourceInitial[id]=raw;d.resourceCurrent[id]={...raw};}else d.stats[id]=raw;
    addEditPlacement(`stat:${id}`);
   }
   statCatalogDialog.close();renderCharacterPanel();
  }catch(error){toast(error.message);}
 };detail.append(add);
}
async function openStatCatalog(){
 if(!characterEditSession||!isEditorView())return;
 if(!resourceDefinitionRegistry||!actionDefinitionRegistry){try{await refreshResourceDefinitions();}catch{return;}}
 if(!characterEditSession)return;
 catalogCache=null;catalogLimit=90;catalogLastQuery='';catalogLastListKey='';
 catalogState.kind=characterActiveTab==='actions'?'action':'stat';catalogState.selected='';catalogState.tab='existing';catalogEl('[data-catalog-query]').value='';
 statCatalogDialog.querySelector('[data-catalog-tab="new"]').hidden=!!presetSheetState;statCatalogDialog.showModal();renderStatCatalog();catalogEl('[data-catalog-query]').focus();
}
statCatalogDialog.addEventListener('close',()=>{catalogState.selected='';catalogCache=null;catalogLastListKey='';if(catalogSearchTimer)clearTimeout(catalogSearchTimer);catalogSearchTimer=null;});
catalogEl('.character-stat-catalog-close').onclick=()=>statCatalogDialog.close();
for(const btn of statCatalogDialog.querySelectorAll('[data-catalog-tab]'))btn.onclick=()=>{catalogState.tab=btn.dataset.catalogTab;renderStatCatalog();};
for(const btn of statCatalogDialog.querySelectorAll('[data-catalog-kind]'))btn.onclick=()=>{catalogState.kind=btn.dataset.catalogKind;catalogLimit=90;catalogState.selected='';renderStatCatalog();};
catalogEl('[data-catalog-query]').oninput=()=>{if(catalogSearchTimer)clearTimeout(catalogSearchTimer);catalogSearchTimer=setTimeout(()=>{catalogSearchTimer=null;catalogLimit=90;catalogState.selected='';renderStatCatalog();},75);};
function selectedActionDefinition(id){return actionDefinitionRegistry?.[id]||sheetSnapshot()?.actions?.[id];}
function dependencyDefinitions(snapshot){return {...(resourceDefinitionRegistry||{}),...(snapshot?.statDefinitions||{}),...Object.fromEntries((characterEditSession?.definitions||[]).map(d=>[d.id,d]))};}
function dependencyStatus(action,snapshot){return actionDependencies(action,snapshot.effective,dependencyDefinitions(snapshot));}
function showActionDependencies(action,snapshot){
 if(!characterEditSession||!action)return;
 const {missing,errors}=dependencyStatus(action,snapshot);
 if(!missing.length&&!errors.length)return;
 const d=characterEditSession,dialog=actionDependenciesDialog,fields=dialog.querySelector('[data-dependencies-fields]');fields.replaceChildren();
 dialog.querySelector('[data-dependencies-intro]').textContent=`Для «${action.name||action.id}» требуются дополнительные характеристики. Изменения будут сохранены вместе с персонажем.`;
 const problem=dialog.querySelector('[data-dependencies-errors]');problem.hidden=!errors.length;problem.textContent=errors.join('. ');
 dialog.querySelector('[data-dependencies-confirm]').disabled=!missing.length;
 const inputs=[];
 for(const {id,definition} of missing){
  const label=document.createElement('label');label.textContent=definition.name||id;
  const input=document.createElement('input');input.type=definition.type==='boolean'?'checkbox':definition.type==='string'?'text':'number';input.step=definition.type==='number'?'any':'1';input.required=input.type!=='checkbox';
  if(definition.default!==undefined&&definition.default!==null){if(input.type==='checkbox')input.checked=!!definition.default.value;else input.value=statInputValue(definition.default);}
  else if(input.type==='checkbox')input.checked=false;
  input.dataset.statId=id;label.append(input);fields.append(label);inputs.push({id,definition,input});
 }
 dialog.querySelector('form').onsubmit=e=>{
  e.preventDefault();if(characterEditSession!==d)return dialog.close();
  const values=[];
  try{for(const {id,definition,input} of inputs)values.push({id,definition,value:statValueFromInput(definition.type,input.value,input.checked)});}
  catch(error){problem.hidden=false;problem.textContent=error.message;return;}
  for(const {id,definition,value} of values){
   if(definition.kind==='resource'){d.resourceInitial[id]=value;d.resourceCurrent[id]=value;}
   else d.stats[id]=value;
   addEditPlacement(`stat:${id}`);
  }
  dialog.close();renderCharacterPanel();
 };
 if(!dialog.open)dialog.showModal();
}
async function assignActionToEdit(id){
 const d=characterEditSession;if(!d||!id||d.actionIds.includes(id))return;
 // Catalog entries are summaries; load full ruleset definitions before checking rolls.
 if(!actionDefinitionRegistry){try{await refreshResourceDefinitions();}catch{return;}}
 if(characterEditSession!==d||d.actionIds.includes(id))return;
 const action=selectedActionDefinition(id);
 if(!action){toast('Не удалось загрузить определение действия');return;}
 d.actionIds.push(id);addEditPlacement(`action:${id}`);renderCharacterPanel();if(!d.presetBase)showActionDependencies(action,editSnapshot(sheetSnapshot()));
}

function discardCharacterPanelDisplay(){characterArtwork.reset();releaseSheetThumbs('list');characterDisplayedID='';characterPanel.dataset.characterId='';characterPanel.hidden=true;characterPanel.inert=false;characterPanel.removeAttribute('aria-busy');$('characterSummary').hidden=true;showCharacterAvatar('','');}
const cloneEdit=value=>JSON.parse(JSON.stringify(value));
function makeCharacterEdit(snapshot){
 const draft={characterId:snapshot.characterId,revision:snapshot.revision,registryRevision:snapshot.registryRevision,
  base:snapshot,name:snapshot.instance.name,description:snapshot.effective?.description||'',expectedInstance:cloneEdit(snapshot.instance),stats:cloneEdit(snapshot.effective.stats||{}),
  resourceInitial:Object.fromEntries(Object.entries(snapshot.effective.resources||{}).map(([id,r])=>[id,cloneEdit(r.initial)])),
  resourceCurrent:Object.fromEntries(Object.entries(snapshot.effective.resources||{}).map(([id,r])=>[id,cloneEdit(r.current)])),
  actionIds:[...(snapshot.effective.actionIds||[])],definitions:[],places:[],saving:false,invalid:new Set(),conflict:false,leaveAfterSave:false,afterSave:null,saveError:''};
 return snapshot.presetMode?presetDraft(snapshot,draft):draft;
}
function editSnapshot(snapshot){
 if(!characterEditSession||characterEditSession.characterId!==snapshot.characterId)return snapshot;
 const d=characterEditSession,resources={};for(const [id,initial] of Object.entries(d.resourceInitial))resources[id]=snapshot.presetMode?(snapshot.effective.resources?.[id]||{initial,current:initial}):{initial,current:d.resourceCurrent[id]||initial};
 return {...snapshot,...(snapshot.presetMode?{instance:{...snapshot.instance,inventory:d.inventory,effectIds:d.effectIds},directEffects:(snapshot.directEffects||[]).filter(e=>d.effectIds.includes(effectDefinitionId(e).replace(/^effect\./,'')))}:{}),effective:{...snapshot.effective,stats:d.stats,resources,actionIds:d.actionIds},statDefinitions:{...snapshot.statDefinitions,...Object.fromEntries(d.definitions.map(x=>[x.id,x]))},actions:{...snapshot.actions,...Object.fromEntries(d.actionIds.filter(id=>actionDefinitionRegistry?.[id]).map(id=>[id,actionDefinitionRegistry[id]]))}};
}
function editChangeValue(id,kind,definition,input,field){
 const d=characterEditSession;if(!d)return;
 try{const value=statValueFromInput(definition.type,input.value,input.checked);
  if(kind==='resource'){if(field==='initial')d.resourceInitial[id]=value;else d.resourceCurrent[id]=value;}
  else d.stats[id]=value;
  d.invalid.delete(`${id}:${field}`);input.classList.remove('character-edit-invalid');
 }catch(error){d.invalid.add(`${id}:${field}`);input.classList.add('character-edit-invalid');input.title=error.message;}
 if(kind==='resource'&&field==='current'){
  const row=input.closest('.character-resource-card'),bar=row?.querySelector('.character-resource-meter-fill'),max=Number(characterEditSession.resourceInitial[id]?.value);
  if(bar&&max>0)bar.style.width=`${Math.max(0,Math.min(100,Number(input.value)/max*100))}%`;
 }
 updateEditButtons();
}
function editInput(id,kind,definition,value,field='value'){
 const input=document.createElement('input');input.className='character-inline-input';input.type=definition.type==='boolean'?'checkbox':definition.type==='string'?'text':'number';
 if(input.type==='number')input.step=definition.type==='integer'?'1':'any';
 if(input.type==='checkbox')input.checked=!!value?.value;else input.value=statInputValue(value);
 input.setAttribute('aria-label',`${definition.name||id}: ${field==='initial'?'исходное значение':field==='current'?'текущее значение':'значение'}`);
 input.oninput=()=>editChangeValue(id,kind,definition,input,field);input.onchange=input.oninput;
 input.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();input.blur();}};
 input.onblur=()=>editChangeValue(id,kind,definition,input,field);
 return input;
}
function removeEditItem(id,kind){
 const d=characterEditSession;if(!d)return;
 if(kind==='action'){d.actionIds=d.actionIds.filter(x=>x!==id);}
 else{delete d.stats[id];delete d.resourceInitial[id];delete d.resourceCurrent[id];d.definitions=d.definitions.filter(x=>x.id!==id);}
 d.places=d.places.filter(x=>x.key!==(kind==='action'?`action:${id}`:`stat:${id}`));
 for(const key of [...d.invalid])if(key.startsWith(`${id}:`))d.invalid.delete(key);
 renderCharacterPanel();
}
function editRemoveButton(id,kind){const b=document.createElement('button');b.type='button';b.className='subtle character-edit-remove';b.title='Убрать у персонажа (определение останется в кампании)';b.textContent='Убрать';b.onclick=()=>removeEditItem(id,kind);return b;}
function playerCharacterHasChanges(){
 const d=playerCharacterDraft;
 return !!(d&&sheetSnapshot()?.characterId===d.characterId&&(d.name.trim()!==d.baseName||d.description.trim()!==d.baseDescription||Object.keys(d.stats).length));
}
function characterEditHasChanges(){
 const d=characterEditSession;if(!d||d.characterId!==sheetSnapshot()?.characterId)return false;
 if(d.presetBase)return presetDraftChanged(d)||d.name.trim()!==d.base.instance.name||d.description.trim()!==(d.base.effective?.description||'')||!!(d.avatarFile||d.selectedMediaAsset||d.placeholderAvatar);
 const current=Object.fromEntries(Object.entries(d.base.effective?.resources||{}).map(([id,value])=>[id,value.current]));
 return characterEditMechanicsChanged(d,d.base)||JSON.stringify(d.resourceCurrent)!==JSON.stringify(current)||d.name.trim()!==(d.base.instance.name||'')||d.description.trim()!==(d.base.effective?.description||'');
}
function canReorderSheet(){return sheetEdit&&!characterPanel.querySelector('.character-stat-value-slot.active');}
function canEditCharacterArtwork(snapshot){
 return !snapshot?.presetMode&&sheetEdit&&!!(characterEditSession||playerCharacterDraft)&&!!snapshot?.permissions?.edit&&!state?.playerPreview;
}
function scheduleCharacterEdit(){
 clearTimeout(characterEditTimer);characterEditTimer=null;
 const d=characterEditSession||playerCharacterDraft;
 if(d&&characterEditSession&&(d.presetBase||bestiary?.actions.inCollection(d.characterId)))return;
 if(!d||d.saving||d.conflict||d.saveError||d.invalid.size||!d.name.trim()||sheetDrag||characterTracePanel.pending||(statCatalogDialog.open||actionDependenciesDialog.open||characterArtwork.dialog.open||inventoryCreator.isOpen()||!!presetSheetState&&!!document.querySelector('dialog:modal'))||mediaLibrary.picker)return;
 if(!(characterEditSession?characterEditHasChanges():playerCharacterHasChanges()))return;
 characterEditTimer=setTimeout(()=>{
  characterEditTimer=null;
  if((characterEditSession||playerCharacterDraft)!==d||d.saving||d.conflict||d.saveError||d.invalid.size||!d.name.trim()||sheetDrag||characterTracePanel.pending||(statCatalogDialog.open||actionDependenciesDialog.open||characterArtwork.dialog.open||inventoryCreator.isOpen()||!!presetSheetState&&!!document.querySelector('dialog:modal'))||mediaLibrary.picker||characterPanel.contains(document.activeElement)&&document.activeElement.matches('textarea,input:not([type=checkbox]):not([type=range]):not([type=file])'))return;
  if(characterEditSession)saveCharacterEdit();else savePlayerCharacterEdit();
 },FORM_AUTOSAVE_DELAY);
}
function updateEditButtons(){
 const d=characterEditSession,identity=d||playerCharacterDraft;$('characterEditHeader').hidden=!identity;$('characterAddToolbar').hidden=!(d&&sheetEdit);
 sheetHintPanel.hidden=!sheetEdit||sheetHintClosed||sheetHintDismissed;
 sheetHint.hidden=sheetHintPanel.hidden;
 collectionFooter.hidden=!d||!(d.presetBase||bestiary?.actions.inCollection(d.characterId));
 sheetHint.textContent=!sheetEdit?'':'Перетаскивайте строки между разделами и вкладками. Правый клик открывает настройки вкладки или раздела.'+(collectionFooter.hidden?' Правки сохраняются автоматически.':'');
 characterPanel.classList.toggle('character-sheet-editing',sheetEdit);characterPanel.classList.toggle('character-drag-locked',sheetEdit&&!canReorderSheet());characterNameRow.hidden=!identity;$('characterName').hidden=!!identity;$('characterDescriptionRow').hidden=!identity;$('characterSubtitle').hidden=!!identity||!$('characterSubtitle').textContent;characterAvatarWrap.classList.toggle('editing',!!identity);
 $('characterMechanicsToggle').classList.toggle('active',sheetEdit);$('characterMechanicsToggle').setAttribute('aria-expanded',String(sheetEdit));if(!characterTopbar.classList.contains('collection-tools'))$('characterMechanicsToggle').textContent=sheetEdit?'Готово':'Настроить';$('characterMechanicsToggle').setAttribute('aria-label',sheetEdit?'Завершить редактирование персонажа':'Настроить персонажа');$('characterMechanicsToggle').title=sheetEdit?'Завершить редактирование (Esc)':'Настроить персонажа';
 characterPanel.inert=characterPanel.hasAttribute('aria-busy')||!!identity?.saving||!!characterTracePanel.pending;
 scheduleCharacterEdit();
 if(!identity){$('characterAddPopover').hidden=true;return;}
 const dirty=d?characterEditHasChanges():playerCharacterHasChanges();
 if(!collectionFooter.hidden){
  collectionFooter.querySelector('small').textContent=dirty?'Есть изменения':'';
  collectionFooter.querySelector('button').disabled=!dirty||d.saving||d.conflict||d.invalid.size>0||!d.name.trim();
 }
 $('characterEditFeedback').textContent=identity.saving?'Сохранение…':identity.conflict?'Данные изменились на сервере. Откройте настройки заново.':identity.saveError||(!identity.name.trim()?'Укажите имя персонажа':identity.invalid.size?'Исправьте недопустимые значения':dirty?'Ожидает сохранения':'');
 if(!d)return;
 for(const el of characterPanel.querySelectorAll('.sheet-entry[draggable],.character-layout-tabs button[draggable],.character-action-section-tabs button[draggable],.sheet-heading[draggable]'))el.draggable=canReorderSheet();
}
function releaseEditSession(){if(statCatalogDialog.open)statCatalogDialog.close();if(actionDependenciesDialog.open)actionDependenciesDialog.close();if(mediaLibrary.picker)mediaLibrary.finishPicker(null);characterEditSession=null;updateEditButtons();}
function releasePlayerEdit(){if(mediaLibrary.picker?.restricted)mediaLibrary.finishPicker(null);playerCharacterDraft=null;scheduleCharacterEdit();}
function savePlayerCharacterEdit(){
 const d=playerCharacterDraft;if(!d||d.saving||!d.name.trim()||d.invalid.size||d.characterId!==sheetSnapshot()?.characterId)return;
 d.saving=true;updateEditButtons();
 try{
  for(const [statId,statValue] of Object.entries(d.stats)){if(!queueCommand('characterStatSet',{characterId:d.characterId,statId,statValue}))throw new Error(`Не удалось сохранить ${statId}`);delete d.stats[statId];}
  const name=d.name.trim(),description=d.description.trim();
  if((name!==d.baseName||description!==d.baseDescription)&&!queueCommand('characterNameSet',{characterId:d.characterId,characterName:name,characterDescription:description}))throw new Error('Не удалось сохранить имя и описание');
  d.baseName=name;d.baseDescription=description;d.saving=false;
  if(d.leaveAfterSave){discardPlayerEdit();d.afterSave?.();return;}
  renderCharacterPanel();
 }catch(error){if(playerCharacterDraft===d){d.saving=false;d.saveError=error.message;updateEditButtons();}}
}
function discardPlayerEdit(){if(playerCharacterDraft?.saving)return false;releasePlayerEdit();sheetEdit=false;renderCharacterPanel();return true;}
function discardEdit(){if(!characterEditSession||characterEditSession.saving)return false;releaseEditSession();sheetEdit=false;characterSettingsOpen=false;renderCharacterPanel();return true;}
function confirmLeaveEdit(afterSave){
 const d=characterEditSession||playerCharacterDraft;
 if(!d)return true;
 if(d.saving){if(!d.leaveAfterSave||afterSave)d.afterSave=afterSave;d.leaveAfterSave=true;return false;}
 const dirty=characterEditSession?characterEditHasChanges():playerCharacterHasChanges();
 if(dirty&&d.name.trim()&&!d.invalid.size&&!d.conflict&&!d.saveError){
  d.leaveAfterSave=true;d.afterSave=afterSave;
  if(characterEditSession)saveCharacterEdit();else savePlayerCharacterEdit();
  return false;
 }
 if(dirty&&!confirm('Несохранённые изменения персонажа будут потеряны. Выйти?'))return false;
 return characterEditSession?discardEdit():discardPlayerEdit();
}
function openCharacterEdit(){const snapshot=sheetSnapshot();if(!snapshot?.permissions?.manage||!isEditorView())return;
 cancelCharacterStatTimers(snapshot.characterId);characterEditSession=makeCharacterEdit(snapshot);sheetHintClosed=false;sheetEdit=true;characterSettingsOpen=false;characterMechanicsOpen=false;
 if(!resourceDefinitionRegistry)refreshResourceDefinitions();renderCharacterPanel();
}
function addEditPlacement(key){const d=characterEditSession;if(!d)return;d.places.push({key,tab:characterActiveTab});}
function applyEditPlacements(d){
 if(!d.places.length)return;
 sheetMutate(layout=>{for(const {key,tab} of d.places){const target=layout.tabs.find(t=>t.id===tab);if(!target)continue;
  for(const t of layout.tabs)for(const section of t.sections)section.items=section.items.filter(x=>x!==key);
  layout.hidden=layout.hidden.filter(x=>x!==key);
  let section=target.sections.find(s=>s.id===`user:added:${tab}`);
  if(!section){section={id:`user:added:${tab}`,name:'Добавлено',view:'grid',collapsed:false,items:[]};target.sections.push(section);}
  section.items.push(key);
 }return layout;});
}
function characterEditMechanicsChanged(d,snapshot){
 const old=snapshot.effective||{},initial=Object.fromEntries(Object.entries(old.resources||{}).map(([id,r])=>[id,r.initial]));
 return d.definitions.length>0||JSON.stringify(d.stats)!==JSON.stringify(old.stats||{})||JSON.stringify(d.resourceInitial)!==JSON.stringify(initial)||JSON.stringify(d.actionIds)!==JSON.stringify(old.actionIds||[]);
}
function collectionEditMask(d){
 const changed=k=>JSON.stringify(d[k])!==JSON.stringify(d.presetBase[k]);
 const mechanics=d.presetBase?['stats','actionIds','resourceInitial'].some(changed):characterEditMechanicsChanged(d,d.base);
 return (mechanics?1:0)|(d.presetBase&&changed('inventory')?2:0)|(d.presetBase&&changed('effectIds')?4:0)|
  (d.description.trim()!==(d.base.effective?.description||'')?8:0)|(d.avatarFile||d.selectedMediaAsset||d.placeholderAvatar?16:0);
}
async function saveCharacterEdit(){const d=characterEditSession;if(!d||d.saving||d.invalid.size||d.conflict)return;
 if(d.presetBase)return savePresetSheetEdit(d);
 if(!d.name.trim())return;
 const original=sheetSnapshot();if(d.characterId!==original?.characterId||!sameCharacterEditInstance(d.expectedInstance,original.instance)){d.conflict=true;updateEditButtons();return;}
 if(characterEditMechanicsChanged(d,original)&&!confirmMechanicalEdit(original)){d.saveError='Изменения механики требуют подтверждения.';d.leaveAfterSave=false;updateEditButtons();return;}
 d.saving=true;updateEditButtons();
 const propagate=bestiary.actions.inCollection(d.characterId);
 try{
   if(propagate&&!await bestiary.actions.confirmChanges(d.characterId,collectionEditMask(d))){
    d.saving=false;d.afterSave=null;d.leaveAfterSave=false;updateEditButtons();return;
   }
   if(characterEditSession!==d)return;
   const request={expectedCharacterRevision:d.revision,expectedRegistryRevision:d.registryRevision,expectedInstance:d.expectedInstance,
     name:d.name.trim(),description:d.description.trim(),stats:d.stats,resourceInitial:d.resourceInitial,resourceCurrent:d.resourceCurrent,actionIds:d.actionIds,
     definitions:d.definitions};
   if(!queueCommand('characterEdit',{characterId:d.characterId,characterEdit:request,...(propagate?{collection:{propagate:true}}:{})})){
     d.saving=false;d.saveError='Не удалось отправить изменения';updateEditButtons();
   }
 }catch(error){if(characterEditSession===d){d.saving=false;d.saveError=`Не удалось подготовить сохранение: ${error.message}`;updateEditButtons();}}
}
async function savePresetSheetEdit(d){
 const current=presetSheetState;if(!current||d!==characterEditSession||!d.name.trim())return;
 d.saving=true;updateEditButtons();
 try{
  if(!await bestiary.actions.confirmChanges(current.id,collectionEditMask(d),true)){
   d.saving=false;d.afterSave=null;d.leaveAfterSave=false;updateEditButtons();return;
  }
  if(current!==presetSheetState||characterEditSession!==d)return;
  const preset=presetSavePayload(d),media={};
  if(d.avatarFile||d.selectedMediaAsset){
   const asset=d.avatarFile?(await uploadSharedMedia(d.avatarFile)).asset.id:d.selectedMediaAsset;
   const catalog=await mediaTransport.list();let path=Object.entries(catalog.rulesetMedia||{}).find(([,id])=>id===asset)?.[0];
   if(!path){path=await mediaTransport.path(d.avatarFile?.name||`${preset.id}.png`,Object.keys(catalog.rulesetMedia||{}));media[path]=asset;}
   preset.artwork=path;preset.avatarAssetId='';
  }else if(d.placeholderAvatar){preset.artwork='';preset.avatarAssetId='';}
  if(current!==presetSheetState||characterEditSession!==d)return;
  const result=await presetAPI(`/api/definitions/preset?id=${encodeURIComponent(current.id)}`,{preset,media,description:d.description.trim(),expectedRevision:d.registryRevision});
  if(current!==presetSheetState||characterEditSession!==d)return;
  current.data=installPresetSheetData({...current.data,...result});
  releaseEditSession();sheetEdit=!d.leaveAfterSave;
  if(sheetEdit)characterEditSession=makeCharacterEdit(current.data.sheet);
  applyEditPlacements(d);renderCharacterPanel();d.afterSave?.();
  if(current===presetSheetState&&current.remoteRevision>result.registryRevision)void presetRegistryChanged(current.remoteRevision);
 }catch(error){if(characterEditSession===d){d.saving=false;d.conflict=/revision|изменился|changed/i.test(error.message);d.saveError=error.message;updateEditButtons();}}
}
// A click on a related floating editor or a modal must not exit sheet editing.
function sheetExternalEditor(target){
 return target?.closest?.('dialog,.action-shortcuts,.character-trace-shell,.character-sheet-hint-panel,.action-reference-shell,.effect-reference-shell,.character-item-drawer,.character-topbar,#mediaLibraryMount,#bestiaryMount,#recentCharacter,#dockBack,#bestiaryToggle,#objectPresetsMount,#objectPresetsToggle,.bestiary-float-handle,#sidebarResize');
}
document.addEventListener('click',event=>{
 const path=event.composedPath();
 if(!sheetEdit||event.defaultPrevented||path.includes(characterPanel)||path.some(sheetExternalEditor)||document.querySelector('dialog:modal')||!characterTracePanel.host.hidden||sheetDrag)return;
 const d=characterEditSession||playerCharacterDraft;
 // Incidental clicks must not discard an invalid or conflicting draft.
 if(d&&!d.leaveAfterSave&&!d.invalid.size&&d.name.trim()&&!d.conflict&&!d.saveError)confirmLeaveEdit();
});
$('characterAddToggle').onclick=()=>openStatCatalog();
characterPanel.addEventListener('focusout',scheduleCharacterEdit);
characterPanel.addEventListener('input',()=>{
 const d=characterEditSession||playerCharacterDraft;
 if(d?.saveError&&!d.conflict){d.saveError='';d.leaveAfterSave=false;d.afterSave=null;updateEditButtons();}
});
statCatalogDialog.addEventListener('close',scheduleCharacterEdit);
actionDependenciesDialog.addEventListener('close',scheduleCharacterEdit);
characterArtwork.dialog.addEventListener('close',scheduleCharacterEdit);
window.addEventListener('beforeunload',event=>{if(characterEditHasChanges()&&!characterEditSession.saving||playerCharacterHasChanges()&&!playerCharacterDraft.saving){event.preventDefault();event.returnValue='';}});

let sheetEdit=false,sheetScope='',sheetLayout=null,sheetRulesetConfig=null,sheetRulesetFingerprint='',sheetDrag=null,sheetDropMarker=null;
let sheetDragContext=null,sheetDragDestination=null,sheetDragPending=null;
const selectedSheetSections=new Map();
let sheetTabScroll=0,actionSectionScroll=0;
const registeredSheetTabs=new WeakSet();
let observedSectionTabs=null;
function markSheetOverflow(host){
 host.classList.toggle('has-tabs-before',host.scrollLeft>1);
 host.classList.toggle('has-tabs-after',host.scrollWidth-host.clientWidth-host.scrollLeft>1);
 if(host.id==='characterLayoutTabs'){
  $('characterTabsPrev').disabled=host.scrollLeft<=1;
  $('characterTabsNext').disabled=host.scrollWidth-host.clientWidth-host.scrollLeft<=1;
 }
}
for(const [id,direction] of [['characterTabsPrev',-1],['characterTabsNext',1]]){
 const button=$(id),tabs=$('characterLayoutTabs');
 button.onclick=()=>tabs.scrollBy({left:direction*Math.max(100,tabs.clientWidth*.75),behavior:'smooth'});
 button.ondragover=event=>{if(sheetDrag&&!button.disabled){event.preventDefault();tabs.scrollLeft+=direction*40;}};
}
const sheetTabObserver=new ResizeObserver(entries=>{for(const {target} of entries)markSheetOverflow(target);});
// Wheel and mouse-drag scrolling for overflowing sheet tabs. Native touch
// scrolling remains available; editing mode preserves HTML drag-and-drop.
function horizontalSheetTabs(host,kind,allowDrag){
 const current=()=>kind==='main'?sheetTabScroll:actionSectionScroll;
 const remember=()=>{if(kind==='main')sheetTabScroll=host.scrollLeft;else actionSectionScroll=host.scrollLeft;};
 host.scrollLeft=current();
 markSheetOverflow(host);
 if(registeredSheetTabs.has(host))return;
 if(kind==='sections')observedSectionTabs=host;
 sheetTabObserver.observe(host);
 registeredSheetTabs.add(host);host.addEventListener('scroll',()=>{remember();markSheetOverflow(host);},{passive:true});
 host.addEventListener('wheel',event=>{
  // The whole tab strip owns wheel input, including at either scroll edge.
  // Never let it scroll the character panel vertically on any sheet tab.
  event.preventDefault();
  if(host.scrollWidth>host.clientWidth){
   host.scrollLeft+=Math.abs(event.deltaX)>Math.abs(event.deltaY)?event.deltaX:event.deltaY;
   remember();
  }
 },{passive:false});
 let drag=null,suppressClick=false;
 host.addEventListener('pointerdown',event=>{
  if(!allowDrag&&kind!=='main'||kind==='main'&&sheetEdit||event.pointerType!=='mouse'||event.button!==0||host.scrollWidth<=host.clientWidth)return;
  drag={id:event.pointerId,startX:event.clientX,initial:host.scrollLeft,moved:false};
  const target=event.target.closest('button')||host;target.setPointerCapture?.(event.pointerId);
 });
 host.addEventListener('pointermove',event=>{
  if(!drag||event.pointerId!==drag.id)return;
  const distance=event.clientX-drag.startX;
  if(!drag.moved&&Math.abs(distance)>5){drag.moved=true;host.classList.add('is-dragging');}
  if(drag.moved){host.scrollLeft=drag.initial-distance;remember();event.preventDefault();}
 });
 const end=event=>{
  if(!drag||event.pointerId!==drag.id)return;
  if(drag.moved){suppressClick=true;setTimeout(()=>{suppressClick=false;},0);}
  drag=null;host.classList.remove('is-dragging');
 };
 host.addEventListener('pointerup',end);host.addEventListener('pointercancel',end);
 host.addEventListener('click',event=>{
  if(suppressClick){event.preventDefault();event.stopImmediatePropagation();suppressClick=false;}
 },true);
}

const sheetSessionFingerprint=value=>{let hash=2166136261;for(const char of String(value||'')){hash=Math.imul(hash^char.charCodeAt(0),16777619);}return (hash>>>0).toString(16);};
const sheetSavedScope=()=>{
 // The browser profile owns these preferences; campaign scope is a safe fallback.
 const metadata=state?.ruleset?.metadata||state?.rulesetMetadata||state?.definitions?.ruleset;
 const rulesetID=metadata?.id||state?.ruleset?.id;
 return rulesetID?`ruleset:${rulesetID}`:`campaign:${campaign?.id||state?.campaign?.id||state?.campaignId||sheetSessionFingerprint(credentials?.session)}`;
};
function sheetEntryList(snapshot){
 const definitions=snapshot.statDefinitions||{},entries=[];
 for(const [id,value] of Object.entries(snapshot.effective?.stats||{}))entries.push({key:`stat:${id}`,type:'stat',name:definitions[id]?.name||id,group:sheetStatGroup(id,definitions[id]?.group),resource:false});
 for(const id of Object.keys(snapshot.effective?.resources||{}))entries.push({key:`stat:${id}`,type:'stat',name:definitions[id]?.name||id,group:sheetStatGroup(id,definitions[id]?.group),resource:true});
 for(const id of sheetActionIDs(snapshot))entries.push({key:`action:${id}`,type:'action',name:snapshot.actions?.[id]?.name||id,group:snapshot.actionGroups?.[id]||snapshot.actions?.[id]?.group||'',resource:false});
 for(const entry of entries){entry.ui=snapshot.sheetEntries?.[entry.key];entry.condition=snapshot.sheetVisible?.[entry.key];}
 return entries;
}
const sheetManage=()=>!!sheetSnapshot()?.permissions?.manage&&isEditorView();
let sheetShowAllStats=false;
const sheetBuildOptions=()=>({editing:sheetEdit,manage:sheetManage(),showAllStats:sheetManage()&&sheetShowAllStats});
function sheetMutate(callback){if(!sheetLayout)return;sheetLayout=normalizeLayout(callback(sheetLayout));saveLayout(sheetScope,sheetLayout,sheetRulesetConfig);if(sheetSnapshot())renderCharacterPanel();}
function sheetTabMenu(tab){
 const options=[];
 const add=(name,action)=>options.push({name,action});
 if(sheetLayout.defaultTab===tab.id)add('Сбросить выбор начальной вкладки',()=>sheetMutate(layout=>{if(sheetRulesetConfig?.defaultTab)layout.defaultTab=sheetRulesetConfig.defaultTab;else delete layout.defaultTab;return layout;}));
 else add('Открывать эту вкладку по умолчанию',()=>sheetMutate(layout=>{layout.defaultTab=tab.id;return layout;}));
 add('Восстановить интерфейс ruleset',()=>{if(!confirm('Сбросить личные настройки вкладок и видимости?'))return;sheetLayout=resetLayout(sheetScope,sheetRulesetConfig);characterActiveTab='';renderCharacterPanel();});
 const snapshot=editSnapshot(sheetSnapshot()),entries=sheetEntryList(snapshot),manage=sheetManage();
 if(manage)add(`${sheetShowAllStats?'✓ ':''}Показывать все характеристики`,()=>{sheetShowAllStats=!sheetShowAllStats;renderCharacterPanel();});
 const hidden=entries.filter(entry=>(entry.ui?.visibility!=='technical'||manage)&&!sheetEntryVisible(sheetLayout,entry,manage));
 if(hidden.length)add(`Показать скрытое (${hidden.length})`,()=>{const answer=prompt(hidden.map((entry,i)=>`${i+1}. ${entry.name}${entry.ui?.visibility==='technical'?' · техническое':''}`).join('\n'));const entry=hidden[Number(answer)-1];if(entry)sheetMutate(layout=>revealSheetEntry(layout,entry.key));});
 const overrides=entries.filter(entry=>sheetLayout.shown?.includes(entry.key));
 if(overrides.length)add('Вернуть автоматическую видимость',()=>{const answer=prompt(overrides.map((entry,i)=>`${i+1}. ${entry.name}`).join('\n'));const entry=overrides[Number(answer)-1];if(entry)sheetMutate(layout=>{layout.shown=layout.shown.filter(key=>key!==entry.key);return layout;});});
 if(sheetEdit){
  if(!['stats','actions','inventory','effects'].includes(tab.id))add('Переименовать вкладку',()=>{const name=prompt('Новое название',tab.name);if(name?.trim())sheetMutate(layout=>{layout.tabs.find(t=>t.id===tab.id).name=name.trim().slice(0,120);return layout;});});
  if(!['stats','inventory','effects'].includes(tab.id))add('Удалить вкладку',()=>sheetMutate(layout=>removeSheetTab(layout,tab.id)));
  add('Создать раздел',()=>{const name=prompt('Название раздела');if(!name?.trim())return;const id=`user:${Date.now().toString(36)}${Math.random().toString(36).slice(2,7)}`;sheetMutate(layout=>{layout.tabs.find(t=>t.id===tab.id).sections.push({id,name:name.trim().slice(0,120),view:'list',collapsed:false,items:[]});return layout;});});
  if(sheetLayout.actionsHidden)add('Вернуть вкладку «Действия»',()=>sheetMutate(layout=>{delete layout.actionsHidden;delete layout.actionsFallback;characterActiveTab='actions';return layout;}));
 }
 const index=Number(prompt(`Вкладка «${tab.name}»:\n${options.map(({name},i)=>`${i+1}. ${name}`).join('\n')}`))-1;
 options[index]?.action();
}
function ensureSheetSection(layout,tab,section){const target=layout.tabs.find(t=>t.id===tab.id);if(target&&!target.sections.some(s=>s.id===section.id))target.sections.push({...section,items:[...section.items]});return layout;}
function sheetSectionMenu(tab,section,entries){
 const actions=['Переименовать','Список / сетка','Свернуть / развернуть','Переместить раздел','Удалить раздел'];
 const answer=prompt(`Раздел «${section.name}»:\n${actions.map((name,i)=>`${i+1}. ${name}`).join('\n')}`);
 if(!answer)return;
 const index=Number(answer);
 if(index===1){const name=prompt('Название раздела',section.name);if(name?.trim())sheetMutate(layout=>{ensureSheetSection(layout,tab,section);layout.tabs.find(t=>t.id===tab.id).sections.find(s=>s.id===section.id).name=name.trim().slice(0,120);return layout;});}
 if(index===2)sheetMutate(layout=>{ensureSheetSection(layout,tab,section);const target=layout.tabs.find(t=>t.id===tab.id).sections.find(s=>s.id===section.id);target.view=target.view==='grid'?'list':'grid';return layout;});
 if(index===3)sheetMutate(layout=>{ensureSheetSection(layout,tab,section);const target=layout.tabs.find(t=>t.id===tab.id).sections.find(s=>s.id===section.id);target.collapsed=!target.collapsed;return layout;});
 if(index===4){const options=sheetLayout.tabs.map(t=>`${t.id}: ${t.name}`).join('\n');const destination=prompt(`Перенести в какую вкладку?\n${options}`,tab.id);if(destination&&destination!==tab.id)sheetMutate(layout=>{ensureSheetSection(layout,tab,section);const from=layout.tabs.find(t=>t.id===tab.id),to=layout.tabs.find(t=>t.id===destination);if(!to)return layout;const pos=from.sections.findIndex(s=>s.id===section.id);if(pos>=0)to.sections.push(...from.sections.splice(pos,1));return layout;});}
 if(index===5)sheetMutate(layout=>{ensureSheetSection(layout,tab,section);const from=layout.tabs.find(t=>t.id===tab.id),old=from.sections.find(s=>s.id===section.id);if(!old)return layout;from.sections=from.sections.filter(s=>s!==old);for(const key of old.items){const destination=sheetEntryTab(layout,key.startsWith('action:')?'action':'stat');const t=layout.tabs.find(t=>t.id===destination);let section=t.sections.find(s=>s.id===`auto:${destination}:${encodeURIComponent(destination==='stats'?'Характеристики':'Прочие действия')}`);if(!section){section={id:`auto:${destination}:${encodeURIComponent(destination==='stats'?'Характеристики':'Прочие действия')}`,name:destination==='stats'?'Характеристики':'Прочие действия',view:destination==='stats'?'list':'grid',collapsed:false,items:[]};t.sections.push(section);}section.items.push(key);}return layout;});
}
function sheetEntryMenu(key,entries){
 const options=buildSheet(sheetLayout,entries,sheetBuildOptions()).tabs.flatMap(tab=>tab.sections.map(section=>({tab,section})));
 const names=options.map((option,index)=>`${index+1}. ${option.tab.name} / ${option.section.name}`).join('\n');
 const answer=prompt(`Элемент ${key}\n0. Скрыть\n${names}`);if(answer===null)return;
 if(answer==='0')sheetMutate(layout=>{for(const tab of layout.tabs)for(const section of tab.sections)section.items=section.items.filter(item=>item!==key);layout.hidden.push(key);layout.shown=(layout.shown||[]).filter(item=>item!==key);return layout;});
 else{const option=options[Number(answer)-1];if(option)sheetMutate(layout=>{const tab=layout.tabs.find(t=>t.id===option.tab.id);if(!tab.sections.some(s=>s.id===option.section.id))tab.sections.push({...option.section,items:[]});return moveEntry(layout,key,option.tab.id,option.section.id);});}
}
function clearSheetDrag(){
 clearSheetDragPreview();
 sheetDropMarker?.remove();sheetDropMarker=null;
 document.querySelectorAll('.sheet-entry-moving,.sheet-drop,.sheet-section-insert-before,.sheet-section-insert-after').forEach(node=>node.classList.remove('sheet-entry-moving','sheet-drop','sheet-section-insert-before','sheet-section-insert-after'));
 const wasDragging=!!sheetDrag;sheetDrag=null;if(wasDragging)scheduleCharacterEdit();
}
function previewSheetDrop(event,listing){
 if(sheetDrag?.kind!=='item')return;
 event.preventDefault();event.stopPropagation();event.dataTransfer.dropEffect='move';
 if(!sheetDropMarker){sheetDropMarker=document.createElement('div');sheetDropMarker.className='sheet-drop-placeholder';sheetDropMarker.textContent='Переместить сюда';}
 const grid=listing.classList.contains('sheet-grid');let before=null;
 for(const node of listing.querySelectorAll(':scope > .sheet-entry')){
  const box=node.getBoundingClientRect();
  if(event.clientY<box.top+box.height/2 || grid&&event.clientY<box.bottom&&event.clientX<box.left+box.width/2){before=node;break;}
 }
 if(sheetDropMarker.parentElement!==listing||sheetDropMarker.nextElementSibling!==before){sheetDropMarker.parentElement?.classList.remove('sheet-drop');listing.insertBefore(sheetDropMarker,before);}
 listing.classList.add('sheet-drop');
}
function moveSheetItems(layout,keys,tabID,sectionID,before=''){
 const unique=[...new Set(keys)];
 for(const key of before?[...unique].reverse():unique)layout=moveEntry(layout,key,tabID,sectionID,before);
 return layout;
}
function finishSheetDrop(tab,section){
 if(sheetDrag?.kind!=='item')return;
 const keys=sheetDrag.keys||[sheetDrag.key];
 let next=sheetDropMarker?.nextElementSibling;
 while(next&&keys.includes(next.dataset.sheetItem))next=next.nextElementSibling;
 const before=next?.dataset?.sheetItem||'';
 clearSheetDrag();
 sheetMutate(layout=>{ensureSheetSection(layout,tab,section);return moveSheetItems(layout,keys,tab.id,section.id,before);});
}
// Keep the original draggable node mounted while previewing another tab.
// Re-rendering the character panel during native drag-and-drop can cancel the drag.
function clearSheetDragPreview(){
 if(sheetDragPending){clearTimeout(sheetDragPending.timer);sheetDragPending=null;}
 sheetDragDestination=null;
 const preview=document.getElementById('characterSheetDropPreview');preview?.remove();
 $('characterLayoutContent').classList.remove('sheet-drag-original');
 for(const button of $('characterLayoutTabs').querySelectorAll('[role=tab]'))button.setAttribute('aria-selected',String(button.dataset.tabId===characterActiveTab));
}
function sheetTargetSection(tab){
 return tab?.sections.find(section=>section.name==='Прочие действия')||tab?.sections.find(section=>section.items.length&&!['Перемещённые','Добавлено'].includes(section.name))||tab?.sections[0]||{
  id:`user:main:${tab.id}`,name:tab.id==='actions'?'Прочие действия':'Основное',view:'list',collapsed:false,items:[]};
}
function commitSheetItemDrop(tab,section,before=''){
 if(sheetDrag?.kind!=='item'||!tab||!section)return;
 const keys=sheetDrag.keys||[sheetDrag.key];
 characterActiveTab=tab.id;selectedSheetSections.set(tab.id,section.id);
 clearSheetDrag();
 sheetMutate(layout=>{ensureSheetSection(layout,tab,section);return moveSheetItems(layout,keys,tab.id,section.id,before);});
}
function openSheetDragPreview(tabID,sectionID=''){
 if(sheetDrag?.kind!=='item'||!sheetDragContext)return;
 const {full,elements,snapshot}=sheetDragContext;
 const tab=full.tabs.find(row=>row.id===tabID);if(!tab)return;
 const section=tab.sections.find(row=>row.id===sectionID)||sheetTargetSection(tab);
 if(sheetDragDestination?.tabID===tabID&&sheetDragDestination.sectionID===section.id)return;
 sheetDragDestination={tabID,sectionID:section.id};
 sheetDropMarker?.remove();sheetDropMarker=null;
 const body=$('characterLayoutContent');let preview=document.getElementById('characterSheetDropPreview');
 if(!preview){preview=document.createElement('div');preview.id='characterSheetDropPreview';preview.className='character-sheet-drop-preview';body.before(preview);}
 preview.replaceChildren();body.classList.add('sheet-drag-original');
 for(const button of $('characterLayoutTabs').querySelectorAll('[role=tab]'))button.setAttribute('aria-selected',String(button.dataset.tabId===tabID));
 const sectionList=tab.sections.length?tab.sections:[section];
 /* Secondary drag-preview tabs (disabled together with the secondary strip).
 const nav=document.createElement('nav');nav.className='character-action-section-tabs sheet-drag-preview-tabs';nav.setAttribute('aria-label',`Разделы вкладки ${tab.name}`);
 for(const option of sectionList){
  const button=document.createElement('button');button.type='button';button.textContent=option.name;
  button.setAttribute('aria-selected',String(option.id===section.id));
  button.ondragover=event=>{if(sheetDrag?.kind==='item'){event.preventDefault();queueSheetDragPreview(tabID,option.id);}};
  button.ondrop=event=>{if(sheetDrag?.kind!=='item')return;event.preventDefault();event.stopPropagation();commitSheetItemDrop(tab,option);};
  nav.append(button);
 }
 preview.append(nav);
 */
 const groups=groupSheetActionSources(snapshot,sectionList);
 for(const destination of sectionList){
 const heading=document.createElement('div');heading.className='sheet-heading sheet-drag-preview-heading';heading.textContent=destination.name;preview.append(heading);
 const listing=document.createElement('div');listing.className='sheet-list';listing.classList.add('sheet-drag-preview-list');
 for(const key of destination.items){
  if(groups.handled.has(key)&&!groups.byEntry.has(key))continue;
  const sourceGroups=groups.byEntry.get(key);
  const displays=sourceGroups?.length?sourceGroups.map(group=>renderSourceActionGroup(snapshot,group,{dragPreview:true})):[elements.get(key)?.cloneNode(true)];
  for(const display of displays){if(!display)continue;
   const frame=document.createElement('div');frame.className='sheet-entry'+(key.startsWith('stat:')?' sheet-entry-stat':'');frame.dataset.sheetItem=key;
   frame.append(display);listing.append(frame);
  }
 }
 listing.ondragover=event=>previewSheetDrop(event,listing);
 listing.ondrop=event=>{if(sheetDrag?.kind!=='item')return;event.preventDefault();event.stopPropagation();let next=sheetDropMarker?.parentElement===listing?sheetDropMarker.nextElementSibling:null;const keys=sheetDrag.keys||[sheetDrag.key];while(next&&keys.includes(next.dataset.sheetItem))next=next.nextElementSibling;commitSheetItemDrop(tab,destination,next?.dataset.sheetItem||'');};
 preview.append(listing);
 }
}
function queueSheetDragPreview(tabID,sectionID=''){
 if(sheetDrag?.kind!=='item')return;
 const key=`${tabID}/${sectionID}`;
 if(sheetDragPending?.key===key)return;
 if(sheetDragPending)clearTimeout(sheetDragPending.timer);
 // A short hover prevents accidental switches when crossing tab labels.
 sheetDragPending={key,timer:setTimeout(()=>{sheetDragPending=null;openSheetDragPreview(tabID,sectionID);},160)};
}
function renderSheetLayout(snapshot,full,entries,revealActive,searchResults=null){
 if(characterBrowseID!==snapshot.characterId){characterBrowseID=snapshot.characterId;characterBrowseAction='';characterBrowseItem='';closeInventoryDrawer();characterInventoryFilter='all';characterEffectFilter='active';effectReferencePanel.close();selectedSheetSections.clear();actionSectionScroll=0;}
 if(characterEditSession){for(const {key,tab} of characterEditSession.places){for(const t of full.tabs)for(const section of t.sections)section.items=section.items.filter(x=>x!==key);let target=full.tabs.find(t=>t.id===tab);if(!target)continue;let group=target.sections.find(x=>x.id===`user:added:${tab}`);if(!group){group={id:`user:added:${tab}`,name:'Добавлено',view:'grid',collapsed:false,items:[]};target.sections.push(group);}group.items.push(key);}}
 const tabs=$('characterLayoutTabs'),body=$('characterLayoutContent');
 const elements=new Map([...document.querySelectorAll('#characterLayoutContent [data-sheet-item],#characterStats [data-sheet-item],#characterResources [data-sheet-item],#characterActions [data-sheet-item]')].map(node=>[node.dataset.sheetItem,node]));
 sheetDragContext={full,elements,snapshot};clearSheetDragPreview();
 if(observedSectionTabs){sheetTabObserver.unobserve(observedSectionTabs);observedSectionTabs=null;}
 tabs.replaceChildren();body.replaceChildren();
 for(const tab of full.tabs){
  const button=document.createElement('button');button.type='button';button.textContent=tab.name;button.setAttribute('role','tab');button.setAttribute('aria-selected',String(characterActiveTab===tab.id));button.onclick=()=>{characterActiveTab=tab.id;if(characterSearching()){for(const option of tabs.querySelectorAll('[role=tab]'))option.setAttribute('aria-selected',String(option===button));characterPanel.dataset.renderedTab=characterActiveTab;return;}closeInventoryDrawer();renderCharacterPanel();};
  button.dataset.tabId=tab.id;
  button.title=sheetLayout.defaultTab===tab.id?'Вкладка по умолчанию · правый клик для настройки':'Правый клик для настройки вкладки';
  button.oncontextmenu=event=>{event.preventDefault();sheetTabMenu(tab);};
  if(sheetEdit){
   button.draggable=canReorderSheet();button.ondragend=clearSheetDrag;
   button.ondragstart=event=>{if(!canReorderSheet()){event.preventDefault();return;}clearSheetDrag();sheetDrag={kind:'tab',id:tab.id};event.dataTransfer.setData('text/plain',tab.id);};
   button.ondragover=event=>{if(!sheetDrag)return;event.preventDefault();if(sheetDrag.kind==='item')queueSheetDragPreview(tab.id);};
   button.ondrop=event=>{
    if(!sheetDrag)return;event.preventDefault();event.stopPropagation();
    if(sheetDrag.kind==='item'){const dest=sheetDragDestination?.tabID===tab.id?sheetDragDestination:null;const section=tab.sections.find(s=>s.id===dest?.sectionID)||sheetTargetSection(tab);commitSheetItemDrop(tab,section);return;}
    sheetDropMarker?.remove();sheetDropMarker=null;
    const moving={...sheetDrag};clearSheetDrag();
    if(moving.kind==='section')sheetMutate(layout=>{const from=layout.tabs.find(t=>t.id===moving.tab),to=layout.tabs.find(t=>t.id===tab.id);const section=from?.sections.find(s=>s.id===moving.id)||full.tabs.find(t=>t.id===moving.tab)?.sections.find(s=>s.id===moving.id);if(section&&from&&to&&from!==to){from.sections=from.sections.filter(s=>s.id!==section.id);to.sections.push({...section,items:[...section.items]});}characterActiveTab=tab.id;return layout;});
    else if(moving.kind==='tab')sheetMutate(layout=>{const before=layout.tabs.findIndex(t=>t.id===tab.id),from=layout.tabs.findIndex(t=>t.id===moving.id);if(from>=0&&before>=0)layout.tabs.splice(before,0,...layout.tabs.splice(from,1));return layout;});
   };
  }

  tabs.append(button);
 }
 if(sheetEdit){const add=document.createElement('button');add.type='button';add.textContent='+';add.title='Новая вкладка';add.onclick=()=>{const name=prompt('Название новой вкладки');if(name?.trim())sheetMutate(layout=>{const id=`user:${Date.now().toString(36)}${Math.random().toString(36).slice(2,7)}`;layout.tabs.push({id,name:name.trim().slice(0,120),sections:[]});characterActiveTab=id;return layout;});};tabs.append(add);}
 horizontalSheetTabs(tabs,'main',!sheetEdit);
 if(revealActive){
  const active=tabs.querySelector('[aria-selected="true"]');
  if(active){const bounds=active.getBoundingClientRect(),strip=tabs.getBoundingClientRect();tabs.scrollLeft+=bounds.right>strip.right?bounds.right-strip.right:Math.min(0,bounds.left-strip.left);sheetTabScroll=tabs.scrollLeft;markSheetOverflow(tabs);}
 }
 if(searchResults){renderCharacterSearchContent(snapshot,searchResults);return;}
 const selected=full.tabs.find(t=>t.id===characterActiveTab);
 if(!selected)return;
 if(selected.id!=='inventory'&&!inventoryDrawer.hidden)closeInventoryDrawer();
  const legacyActionInTab=selected.sections.some(section=>section.items.some(key=>key.startsWith('action:')&&!snapshot.actions?.[key.slice(7)]?.v04));
  const sourceGroups=groupSheetActionSources(snapshot,selected.sections);
  const useBrowser=!sheetEdit&&legacyActionInTab&&canInspectAction(snapshot);
  const browser=useBrowser?document.createElement('div'):null;
  const sheetMain=useBrowser?document.createElement('div'):body;
  if(browser){browser.className='character-table-browser';sheetMain.className='character-table-main';browser.append(sheetMain);const detail=document.createElement('aside');detail.className='character-table-detail';detail.id='characterTableInspector';browser.append(detail);body.append(browser);}
  if(selected.id==='effects'){
   sheetMain.append(renderCharacterEffects(snapshot));
  }
  if(selected.id==='inventory'){
   const section=document.createElement('section');section.className='character-section character-inventory-section';
   const title=document.createElement('h3');title.textContent='Инвентарь';
   const heading=document.createElement('div');heading.className='character-inventory-title';heading.append(title);
   if(snapshot.permissions?.manage&&isEditorView()&&(!characterEditSession||snapshot.presetMode)){const grant=document.createElement('button');grant.type='button';grant.className='subtle character-inventory-grant';grant.innerHTML=bestiaryIcon('plus')+'<span>Предметы…</span>';grant.onclick=()=>{if(snapshot.presetMode){if(!characterEditSession)openCharacterEdit();inventoryCreator.open(snapshot.characterId,null,{existingOnly:true});}else inventoryCreator.open(snapshot.characterId);};heading.append(grant);}
   section.append(heading);
   const browse=document.createElement('div');browse.id='characterInventoryBrowse';section.append(browse);sheetMain.append(section);
  }
 // Temporarily show all sections within the primary tab. Keep the second-tier
 // implementation below for reactivation; the layout model remains unchanged.
 const sectionTabsActive=false;
 let visibleSections=sheetEdit?selected.sections:selected.sections.filter(section=>section.items.some(key=>!sourceGroups?.handled.has(key)||sourceGroups.byEntry.has(key)));
 /* Secondary tab strip (disabled): restore sectionTabsActive and this block to re-enable.
 if(sectionTabsActive){
  visibleSections=sheetEdit?selected.sections:selected.sections.filter(section=>section.items.some(key=>!sourceGroups?.handled.has(key)||sourceGroups.byEntry.has(key)));
  if(!visibleSections.some(section=>section.id===selectedSheetSections.get(selected.id)))selectedSheetSections.set(selected.id,visibleSections[0]?.id||'');
  const nav=document.createElement('nav');nav.className='character-action-section-tabs';nav.setAttribute('role','tablist');nav.setAttribute('aria-label','Разделы текущей вкладки');
  for(const section of visibleSections){
   const button=document.createElement('button');button.type='button';button.setAttribute('role','tab');button.setAttribute('aria-selected',String(section.id===selectedSheetSections.get(selected.id)));button.textContent=section.name;
   button.onclick=()=>{selectedSheetSections.set(selected.id,section.id);renderCharacterPanel();};
   if(sheetEdit){
    button.draggable=canReorderSheet();
    button.ondragstart=event=>{if(!canReorderSheet()){event.preventDefault();return;}clearSheetDrag();sheetDrag={kind:'section',id:section.id,tab:selected.id};event.dataTransfer.effectAllowed='move';event.dataTransfer.setData('text/plain',section.id);};
    button.ondragend=clearSheetDrag;
    button.ondragover=event=>{if(sheetDrag?.kind==='item'){event.preventDefault();queueSheetDragPreview(selected.id,section.id);}else if(sheetDrag?.kind==='section')event.preventDefault();};
    button.ondrop=event=>{if(sheetDrag?.kind==='item'){event.preventDefault();event.stopPropagation();commitSheetItemDrop(selected,section);return;}if(sheetDrag?.kind!=='section')return;event.preventDefault();event.stopPropagation();const movingID=sheetDrag.id;clearSheetDrag();sheetMutate(layout=>{
     const active=layout.tabs.find(t=>t.id===selected.id);const source=selected.sections.find(row=>row.id===movingID),target=selected.sections.find(row=>row.id===section.id);
     if(!active||!source||!target||movingID===section.id)return layout;
     ensureSheetSection(layout,selected,source);ensureSheetSection(layout,selected,target);
     const from=active.sections.findIndex(row=>row.id===movingID),to=active.sections.findIndex(row=>row.id===section.id);
     if(from>=0&&to>=0)active.sections.splice(from<to?to-1:to,0,...active.sections.splice(from,1));
     return layout;
    });};
    button.oncontextmenu=event=>{event.preventDefault();sheetSectionMenu(selected,section,entries);};
   }
   nav.append(button);
  }
  if(sheetEdit){
   const add=document.createElement('button');add.type='button';add.className='sheet-section-add';add.textContent='+ Раздел';add.title='Создать раздел в текущей вкладке';
   add.onclick=()=>{const name=prompt('Название раздела');if(!name?.trim())return;const id=`user:${Date.now().toString(36)}${Math.random().toString(36).slice(2,7)}`;selectedSheetSections.set(selected.id,id);sheetMutate(layout=>{layout.tabs.find(t=>t.id===selected.id).sections.push({id,name:name.trim().slice(0,120),view:'list',collapsed:false,items:[]});return layout;});};nav.append(add);
   const hidden=entries.filter(entry=>sheetLayout.hidden.includes(entry.key));if(hidden.length){const restore=document.createElement('button');restore.type='button';restore.className='sheet-section-add';restore.textContent=`Скрытые (${hidden.length})`;restore.onclick=()=>{const answer=prompt(hidden.map((entry,i)=>`${i+1}. ${entry.name}`).join('\n'));const entry=hidden[Number(answer)-1];if(entry)sheetMutate(layout=>{layout.hidden=layout.hidden.filter(item=>item!==entry.key);return layout;});};nav.append(restore);}
  }
  body.prepend(nav);horizontalSheetTabs(nav,'sections',!sheetEdit);
  visibleSections=visibleSections.filter(section=>section.id===selectedSheetSections.get(selected.id));
 }
 */
 if(sheetEdit){const add=document.createElement('button');add.type='button';add.className='subtle sheet-section-add';add.textContent='+ Раздел';add.onclick=()=>{const name=prompt('Название раздела');if(!name?.trim())return;sheetMutate(layout=>{layout.tabs.find(t=>t.id===selected.id).sections.push({id:`user:${Date.now().toString(36)}${Math.random().toString(36).slice(2,7)}`,name:name.trim().slice(0,120),view:'list',collapsed:false,items:[]});return layout;});};sheetMain.append(add);}
 for(const section of visibleSections){
  const wrapper=document.createElement('section');wrapper.className='character-section sheet-section';wrapper.dataset.section=section.id;
  const heading=document.createElement('div');heading.className='sheet-heading';if(sheetEdit){heading.draggable=canReorderSheet();heading.ondragend=clearSheetDrag;heading.ondragstart=event=>{if(!canReorderSheet()){event.preventDefault();return;}clearSheetDrag();sheetDrag={kind:'section',id:section.id,tab:selected.id};event.dataTransfer.setData('text/plain',section.id);};wrapper.ondragover=event=>{if(sheetDrag?.kind!=='section'||sheetDrag.id===section.id)return;event.preventDefault();event.stopPropagation();const after=event.clientY> wrapper.getBoundingClientRect().top+wrapper.offsetHeight/2;document.querySelectorAll('.sheet-section-insert-before,.sheet-section-insert-after').forEach(n=>n.classList.remove('sheet-section-insert-before','sheet-section-insert-after'));wrapper.classList.add(after?'sheet-section-insert-after':'sheet-section-insert-before');};wrapper.ondragleave=event=>{if(!wrapper.contains(event.relatedTarget))wrapper.classList.remove('sheet-section-insert-before','sheet-section-insert-after');};wrapper.ondrop=event=>{if(sheetDrag?.kind!=='section')return;event.preventDefault();event.stopPropagation();const moving={...sheetDrag},after=event.clientY>wrapper.getBoundingClientRect().top+wrapper.offsetHeight/2;clearSheetDrag();if(moving.id===section.id)return;sheetMutate(layout=>{const from=layout.tabs.find(t=>t.id===moving.tab),to=layout.tabs.find(t=>t.id===selected.id);const source=full.tabs.find(t=>t.id===moving.tab)?.sections.find(x=>x.id===moving.id);if(!from||!to||!source)return layout;for(const row of selected.sections)ensureSheetSection(layout,selected,row);ensureSheetSection(layout,full.tabs.find(t=>t.id===moving.tab),source);const original=from.sections.find(x=>x.id===moving.id);from.sections=from.sections.filter(x=>x.id!==moving.id);const index=to.sections.findIndex(x=>x.id===section.id);to.sections.splice(index<0?to.sections.length:index+(after?1:0),0,original);return layout;});};}const collapse=document.createElement('button');collapse.type='button';collapse.className='subtle';collapse.textContent=`${section.collapsed?'▸':'▾'} ${section.name}`;collapse.onclick=()=>sheetMutate(layout=>{const target=layout.tabs.find(t=>t.id===selected.id)?.sections.find(s=>s.id===section.id);if(!target){const targetSection={...section,collapsed:!section.collapsed};layout.tabs.find(t=>t.id===selected.id).sections.push(targetSection);}else target.collapsed=!target.collapsed;return layout;});heading.append(collapse);
  if(sheetEdit){const more=document.createElement('button');more.type='button';more.textContent='⋯';more.className='subtle';more.onclick=()=>sheetSectionMenu(selected,section,entries);heading.append(more);heading.oncontextmenu=event=>{event.preventDefault();sheetSectionMenu(selected,section,entries);};}
  if(!sectionTabsActive&&(sheetEdit||section.configured)){if(!sheetEdit){const label=document.createElement('h3');label.textContent=section.name;label.className='sheet-rule-section-title';wrapper.append(label);}else wrapper.append(heading);}const listing=document.createElement('div');const hasGroups=section.items.some(key=>sourceGroups?.handled.has(key));const tableActions=!sheetEdit&&!hasGroups&&section.items.length>0&&section.items.every(key=>key.startsWith('action:'));listing.className=sheetEdit?'sheet-list':hasGroups?'sheet-source-actions'+(section.explicitView&&section.view==='grid'?' sheet-source-grid':''):tableActions&&!section.explicitView?'sheet-action-table':section.view==='grid'?'sheet-grid':'sheet-list';if(!sheetEdit&&section.explicitView&&section.view==='grid')listing.classList.add('sheet-rule-grid');if(tableActions&&!section.explicitView){const header=document.createElement('div');header.className='character-action-columns';for(const label of ['ДЕЙСТВИЕ','ФОРМУЛА']){const cell=document.createElement('span');cell.textContent=label;header.append(cell);}listing.append(header);}listing.hidden=!sectionTabsActive&&sheetEdit&&section.collapsed;if(sheetEdit)listing.style.minHeight='28px';
  if(sheetEdit){
   listing.ondragover=event=>previewSheetDrop(event,listing);
   listing.ondrop=event=>{if(sheetDrag?.kind!=='item')return;event.preventDefault();event.stopPropagation();finishSheetDrop(selected,section);};
  }
  const appendSheetEntry=(item,key,relatedKeys=[key])=>{
   const frame=document.createElement('div');frame.className='sheet-entry'+(key.startsWith('stat:')?' sheet-entry-stat':'');frame.dataset.sheetItem=key;
   if(sheetEdit){
    frame.draggable=canReorderSheet();frame.classList.add('sheet-entry-draggable');
    frame.title='Перетащите строку, чтобы переместить её. Правой кнопкой можно скрыть или перенести элемент.';
    frame.ondragstart=event=>{
     if(!canReorderSheet()||event.target.closest('input,textarea,select')){event.preventDefault();return;}
     clearSheetDrag();sheetDrag={kind:'item',key,keys:relatedKeys};event.dataTransfer.effectAllowed='move';event.dataTransfer.setData('text/plain',key);frame.classList.add('sheet-entry-moving');
    };
    frame.ondragend=clearSheetDrag;
    frame.oncontextmenu=event=>{if(event.target.closest('input,textarea,select'))return;event.preventDefault();sheetEntryMenu(key,entries);};
    frame.ondragover=event=>previewSheetDrop(event,listing);
    frame.ondrop=event=>{if(sheetDrag?.kind!=='item')return;event.preventDefault();event.stopPropagation();finishSheetDrop(selected,section);};
   }
   frame.append(item);listing.append(frame);
  };
  for(const key of section.items){
   if(sourceGroups?.handled.has(key)){
    for(const group of sourceGroups.byEntry.get(key)||[])appendSheetEntry(renderSourceActionGroup(snapshot,group),key,[...new Set(group.choices.map(choice=>`action:${choice.actionId}`))]);
    continue;
   }
   const item=elements.get(key);if(item)appendSheetEntry(item,key);
  }
  wrapper.append(listing);
  if(!(hasGroups&&!sheetEdit&&!listing.children.length))sheetMain.append(wrapper);
 }
 if(useBrowser&&selected.id!=='inventory'){const ids=selected.sections.flatMap(section=>section.items.filter(key=>key.startsWith('action:')&&!snapshot.actions?.[key.slice(7)]?.v04).map(key=>key.slice(7)));if(!ids.includes(characterBrowseAction))characterBrowseAction=ids[0]||'';characterSelectAction(snapshot,characterBrowseAction,characterBrowseOpen);}
}
function syncCharacterSearchBar(){
 const input=$('characterGlobalSearch');
 $('characterSearchBar').hidden=sheetEdit;input.disabled=sheetEdit;
 if(input.value!==characterSearchQuery)input.value=characterSearchQuery;
 $('characterSearchClear').hidden=!characterSearchQuery;
}
function resetCharacterSearch(){characterSearchQuery='';characterSearchResults=null;syncCharacterSearchBar();}
function highlightCharacterSearch(root){
 for(const mark of root.querySelectorAll('mark.character-search-match')){const parent=mark.parentNode;mark.replaceWith(document.createTextNode(mark.textContent));parent.normalize();}
 const query=normalizeSheetSearch(characterSearchQuery);if(!query)return;
 const labels='.character-stat-name,.character-action-pick,.character-source-roll-name>span,.character-source-name,.character-table-pick>span:last-child>strong,.character-table-pick>span:last-child>small,.character-effect-name,.character-effect-origin';
 for(const label of root.querySelectorAll(labels)){
  // Only plain text nodes; never touch icons, inputs, listeners or HTML from a ruleset.
  for(const node of [...label.childNodes]){
   if(node.nodeType!==3)continue;
   const value=node.textContent,folded=value.toLocaleLowerCase('ru').replaceAll('ё','е');
   let start=0,index=folded.indexOf(query);if(index<0)continue;
   const fragment=document.createDocumentFragment();
   while(index>=0){fragment.append(value.slice(start,index));const mark=document.createElement('mark');mark.className='character-search-match';mark.textContent=value.slice(index,index+query.length);fragment.append(mark);start=index+query.length;index=folded.indexOf(query,start);}
   fragment.append(value.slice(start));node.replaceWith(fragment);
  }
 }
}
function renderCharacterSearchContent(snapshot,results){
 const body=$('characterLayoutContent');
 hideStatInspection();releaseSheetThumbs('list');body.replaceChildren();
 if(sheetDragContext)sheetDragContext.elements.clear();
 // The staging containers use the same card factories as normal tabs.
 const keys=new Set(results.stats);
 if(keys.size){renderCharacterStats(snapshot,keys);renderCharacterResources(snapshot,keys);}
 else for(const id of ['characterStats','characterResources','characterStatEditor','characterResourceInitialEditor'])$(id).replaceChildren();
 if(results.fallbackActions.length)renderCharacterActions(snapshot,new Set(results.fallbackActions));
 else for(const id of ['characterActions','characterActionRemoveList'])$(id).replaceChildren();
 const summary=document.createElement('div');summary.className='character-search-summary';summary.setAttribute('role','status');summary.textContent=`Результаты поиска · ${results.count}`;body.append(summary);
 const section=(name,cls)=>{
  const group=document.createElement('section');group.className='character-section character-search-group';
  const title=document.createElement('h3');title.className='sheet-rule-section-title';title.textContent=name;
  const list=document.createElement('div');list.className=cls;group.append(title,list);body.append(group);return list;
 };
 if(results.actionGroups.length||results.fallbackActions.length){
  const list=section('Действия','sheet-source-actions');
  for(const group of results.actionGroups)list.append(renderSourceActionGroup(snapshot,group,{searchMode:true}));
  const fallback=[...$('characterActions').children];
  if(fallback.length){
   const inspect=canInspectAction(snapshot)&&fallback.some(card=>!snapshot.actions?.[card.dataset.actionId]?.v04);
   if(inspect){
    const browser=document.createElement('div');browser.className='character-table-browser';
    const main=document.createElement('div');main.className='character-table-main';main.append(...fallback);
    const detail=document.createElement('aside');detail.className='character-table-detail';detail.id='characterTableInspector';browser.append(main,detail);list.append(browser);
   }else list.append(...fallback);
  }
 }
 if(results.stats.length){
  const list=section('Характеристики','sheet-list');
  for(const card of [...$('characterStats').children,...$('characterResources').children]){const frame=document.createElement('div');frame.className='sheet-entry sheet-entry-stat';frame.append(card);list.append(frame);}
 }
 if(results.items.length){const list=section('Предметы','character-inventory-section');list.id='characterInventoryBrowse';renderCharacterInventory(snapshot,results.items);}
 else if(!inventoryDrawer.hidden)closeInventoryDrawer();
 if(results.effects.length)section('Эффекты','character-search-effects').append(renderCharacterEffects(snapshot,null,results.effects));
 if(!results.count){const empty=document.createElement('p');empty.className='muted character-search-empty';empty.textContent='Ничего не найдено. Попробуйте другой запрос.';body.append(empty);}
 highlightCharacterSearch(body);characterSearchResults=results;
}
function updateCharacterSearch(raw){
 const before=normalizeSheetSearch(characterSearchQuery);characterSearchQuery=raw;syncCharacterSearchBar();
 if(before===normalizeSheetSearch(raw))return;
 const snapshot=sheetSnapshot();if(!snapshot||sheetEdit||characterPanel.inert)return;
 closeInventoryDrawer();
 if(!characterSearching()||!sheetDragContext){renderCharacterPanel();return;}
 const results=searchCharacterSheet(snapshot,sheetDragContext.full,sheetEntryList(snapshot),raw);
 if(snapshot===lastRenderedCharacterSnapshot&&results.signature===characterSearchResults?.signature){highlightCharacterSearch($('characterLayoutContent'));characterSearchResults=results;return;}
 renderCharacterSearchContent(snapshot,results);actionProgressPanel.render();
}
$('characterGlobalSearch').oninput=event=>updateCharacterSearch(event.target.value);
$('characterGlobalSearch').onkeydown=event=>{if(event.key==='Escape'&&characterSearchQuery){event.preventDefault();event.stopPropagation();updateCharacterSearch('');}};
$('characterSearchClear').onclick=()=>{$('characterGlobalSearch').focus();updateCharacterSearch('');};
function updateCharacterPanelMode(){
 syncCharacterSearchBar();
 $('characterStatsTab').hidden=true;$('characterActionsTab').hidden=true;
 $('characterSettingsPanel').hidden=!isEditorView()||!!presetSheetState||!(sheetEdit||characterSettingsOpen);
 $('characterSettingsPanel').open=characterSettingsOpen;
 $('characterLayoutToggle').hidden=true;
 $('characterMechanicsToggle').setAttribute('aria-expanded',String(sheetEdit));
 $('characterMechanicsToggle').classList.toggle('active',sheetEdit);
}
$('characterSettingsPanel').ontoggle=()=>{characterSettingsOpen=$('characterSettingsPanel').open;};
$('characterLayoutToggle').onclick=()=>{};
$('characterFloatToggle').onclick=()=>{if(isEditorView()&&sheetIsOpen())showBestiarySheet(true);};
$('characterCenter').onclick=()=>centerMapToken(navigationToken(selected||state?.activeTokenId));
$('characterClose').onclick=()=>{
 const close=()=>sceneUI.close();
 if(confirmLeaveEdit(close))close();
};
$('characterMechanicsToggle').onclick=()=>{
 if(sheetEdit){if(characterEditSession||playerCharacterDraft){confirmLeaveEdit();return;}sheetEdit=false;characterSettingsOpen=false;renderCharacterPanel();return;}
 const snapshot=sheetSnapshot();if(!snapshot)return;
 if(snapshot.permissions.manage&&isEditorView())openCharacterEdit();
 else if(snapshot.permissions?.edit&&!state?.playerPreview){const name=snapshot.instance.name||'',description=snapshot.effective?.description||'';playerCharacterDraft={characterId:snapshot.characterId,name,description,baseName:name.trim(),baseDescription:description.trim(),saving:false,stats:{},invalid:new Set()};sheetHintClosed=false;sheetEdit=true;characterSettingsOpen=false;renderCharacterPanel();}
 else{sheetEdit=true;characterSettingsOpen=false;renderCharacterPanel();}
};
// Frequent server snapshots change values much more often than the sheet
// structure. Preserve live DOM (including scroll and search focus) and only
// update rows whose visible data changed. Structural edits use the full path.
let lastRenderedCharacterSnapshot=null;
const sameVisibleData=(a,b)=>a===b||JSON.stringify(a)===JSON.stringify(b);
// A refill can make a fixed price affordable without changing any roll preview.
function actionPriceChanged(row,snapshot,previous){
 if(row.priceOptions&&row.priceReason!==fixedPriceReason(snapshot,row.priceOptions,state?.initiative,navigationToken,isEditorView()))return true;
 return row.blockedStats?.some(id=>previous.effective?.resources?.[id]?.current?.value!==snapshot.effective?.resources?.[id]?.current?.value||
  previous.effective?.resources?.[id]?.initial?.value!==snapshot.effective?.resources?.[id]?.initial?.value);
}
function patchCharacterLiveView(previous,snapshot){
 const searching=characterSearching();
 const nextSearch=searching&&sheetDragContext?searchCharacterSheet(snapshot,sheetDragContext.full,sheetEntryList(snapshot),characterSearchQuery):null;
 if(searching&&(!nextSearch||nextSearch.signature!==characterSearchResults?.signature))return false;
 const content=$('characterLayoutContent'),grouped=tokenStateRulesByStat(state?.combatSettings);
 // Check derived-field shape before mutating any rows, so the fallback is safe.
 for(const card of content.querySelectorAll('.character-stat-card[data-sheet-item],.character-resource-card[data-sheet-item]')){
  const statID=card.dataset.sheetItem.slice(5),next=snapshot.sheetEntries?.[`stat:${statID}`]?.derived==='hidden'?[]:snapshot.statFields?.[statID]?.derived||[];
  const labels=[...card.querySelectorAll('.character-stat-derived-label')];
  if(labels.length!==next.length||labels.some((el,i)=>el.textContent!==(detailedRules()?next[i].name:derivedDisplayName(snapshot.statDefinitions?.[statID],next[i].name))))return false;
  if(card.classList.contains('character-resource-card')){
   const resource=snapshot.effective?.resources?.[statID];if(!resource)return false;
   const maximum=Number(resource.initial?.value),current=Number(resource.current?.value);
   const needsMeter=['integer','number'].includes(snapshot.statDefinitions?.[statID]?.type||resource.initial?.type)&&Number.isFinite(maximum)&&maximum>0&&Number.isFinite(current);
   if(!!card.querySelector('.character-resource-meter')!==needsMeter)return false;
  }
 }
 for(const card of content.querySelectorAll('.character-stat-card[data-sheet-item]')){
  const id=card.dataset.sheetItem.slice(5),value=snapshot.effective?.stats?.[id],prior=previous.effective?.stats?.[id];
  if(!sameVisibleData(value,prior)){
   const output=card.querySelector('.character-stat-value');
   if(output)output.textContent=value?.type==='boolean'?(value.value?'Да':'Нет'):displayRulesetValue(value?.value);
   renderStatTokenStates(card,snapshot,id,grouped);
  }
  if(!sameVisibleData(previous.statFields?.[id],snapshot.statFields?.[id])){
   const fields=snapshot.statFields?.[id]?.derived||[];
   const outputs=card.querySelectorAll('.character-stat-derived-value');
   outputs.forEach((output,i)=>{output.textContent=displayRulesetValue(fields[i].value);});
  }
 }
 for(const card of content.querySelectorAll('.character-resource-card[data-sheet-item]')){
  const id=card.dataset.sheetItem.slice(5),resource=snapshot.effective.resources[id];
  if(!sameVisibleData(previous.effective?.resources?.[id],resource)){
   renderStatTokenStates(card,snapshot,id,grouped);
   const input=card.querySelector('.character-resource-value-input');
   if(input&&document.activeElement!==input){if(input.dataset.movementResource)input.value=movementSheetValue(resource);else if(input.type==='checkbox')input.checked=!!resource.current.value;else input.value=statInputValue(resource.current);}
   const meter=card.querySelector('.character-resource-meter');
   if(meter){const maximum=Number(resource.initial.value),current=Number(resource.current.value);meter.setAttribute('aria-valuenow',String(current));meter.setAttribute('aria-valuemax',String(maximum));meter.querySelector('.character-resource-meter-fill').style.width=`${Math.max(0,Math.min(100,current/maximum*100))}%`;}
  }
  if(!sameVisibleData(previous.statFields?.[id],snapshot.statFields?.[id])){
   const fields=snapshot.statFields?.[id]?.derived||[];
   card.querySelectorAll('.character-stat-derived-value').forEach((output,i)=>{output.textContent=displayRulesetValue(fields[i].value);});
  }
 }
 for(const row of content.querySelectorAll('.character-source-roll[data-action-id]')){
  const id=row.dataset.actionId,source=row.dataset.sourceId;
  const preview=actionPreviewForSource(snapshot,id,source);
  const stockChanged=preview?.itemSpends?.length&&!sameVisibleData(previous.itemDetails?.[source]?.resources,snapshot.itemDetails?.[source]?.resources);
  if(!stockChanged&&!actionPriceChanged(row,snapshot,previous)&&sameVisibleData(actionPreviewForSource(previous,id,source),preview))continue;
  const item=source?snapshot.instance.inventory.find(entry=>entry.id===source):null;
  const active=document.activeElement,wasFocused=row.contains(active),focusedMode=active?.dataset.modeId;
  const next=renderActionChoiceCard(snapshot,{actionId:id,...(source?{sourceId:source}:{})},item,!!row.querySelector('.character-mode-choices:not([hidden])'));
  row.replaceWith(next);if(searching)highlightCharacterSearch(next);
  if(wasFocused){
   const replacement=active.matches('.action-reference-trigger')?next.querySelector('.action-reference-trigger'):
    [...next.querySelectorAll('.character-mode-choices button')].find(button=>button.dataset.modeId===focusedMode)||next.querySelector('.character-source-roll-content');
   replacement?.focus({preventScroll:true});
  }
 }
 for(const card of content.querySelectorAll('.character-action-card[data-action-id]')){
  const id=card.dataset.actionId;
  if(sameVisibleData(actionFormulaPreviews(previous,id),actionFormulaPreviews(snapshot,id)))continue;
  const note=card.querySelector('.character-action-note');
  note?.replaceWith(renderActionNote(snapshot,id));
 }
 if((searching?nextSearch.effects.length:characterActiveTab==='effects')&&!sameVisibleData(searching?characterSearchResults.effects:characterEffectsFromSnapshot(previous),searching?nextSearch.effects:characterEffectsFromSnapshot(snapshot))){
  const existing=content.querySelector('.character-effects-section');if(!existing)return false;
  const next=renderCharacterEffects(snapshot,existing,searching?nextSearch.effects:null);existing.replaceWith(next);if(searching)highlightCharacterSearch(next);
 }
 // The inventory structure is unchanged, but artwork is projected separately.
 if((searching||characterActiveTab==='inventory')&&!sameVisibleData(previous.itemDetails,snapshot.itemDetails)){
  const loader=sheetThumbLoaders.get('list');
  for(const row of content.querySelectorAll('.character-inventory-row[data-inventory-id]')){
   const id=row.dataset.inventoryId,asset=snapshot.itemDetails?.[id]?.artworkAssetId;
   if(!sameVisibleData(previous.itemDetails?.[id]?.resources,snapshot.itemDetails?.[id]?.resources))row.querySelector('.character-item-resource-summary')?.replaceWith(renderItemResourceSummary(snapshot,id));
   if(asset===previous.itemDetails?.[id]?.artworkAssetId&&snapshot.itemDetails?.[id]?.primaryTag===previous.itemDetails?.[id]?.primaryTag)continue;
   const icon=row.querySelector('.character-table-pick .character-table-icon');if(!icon)continue;
   const img=icon.querySelector('img');if(img)loader?.unobserve(img);
   icon.replaceWith(sheetThumbnail(asset,'list',snapshot.itemDetails?.[id],'item.gear'));
  }
 }
 for(const group of content.querySelectorAll('.character-source-item[data-item-source-id]')){
  const id=group.dataset.itemSourceId,oldDetail=previous.itemDetails?.[id],detail=snapshot.itemDetails?.[id];
  if(!sameVisibleData(oldDetail?.resources,detail?.resources))group.querySelector('.character-item-resource-summary')?.replaceWith(renderItemResourceSummary(snapshot,id));
  if(oldDetail?.artworkAssetId!==detail?.artworkAssetId||oldDetail?.primaryTag!==detail?.primaryTag){
   const icon=group.querySelector('.character-source-icon');
   const img=icon?.querySelector('img');if(img)sheetThumbLoaders.get('list')?.unobserve(img);
   icon?.replaceWith(renderActionSourceIcon(detail));
  }
 }
 // Only the open item's action preview or status may need updating.
 if((searching||characterActiveTab==='inventory')&&!inventoryDrawer.hidden&&(!sameVisibleData(previous.actionPreviews,snapshot.actionPreviews)||!sameVisibleData(previous.itemDetails,snapshot.itemDetails)||[...inventoryDrawer.querySelectorAll('.character-source-roll')].some(row=>actionPriceChanged(row,snapshot,previous)))){
  characterSelectInventory(snapshot,characterBrowseItem,true);
 }
 if(searching)characterSearchResults=nextSearch;
 return true;
}
function renderCharacterPanel(incremental=false){
 renderCharacterPanelContent(incremental);
 workspaceMenus?.syncShortcuts();
 actionProgressPanel.render();
}
function renderCharacterPanelContent(incremental){
 hideStatInspection();
 refreshCharacterTrace(sheetSnapshot());
 if(!effectReferencePanel.host.hidden)effectReferencePanel.refresh(sheetSnapshot());
 if(actionReferencePanel.openId){
  const current=sheetSnapshot();
  if(!current||current.characterId!==actionReferencePanel.characterId||!current.actions?.[actionReferencePanel.openId])actionReferencePanel.close();
  else actionReferencePanel.refresh(current,current.actions[actionReferencePanel.openId],actionReferenceGroup(current,actionReferencePanel.openId));
 }
 if(presetSheetState&&!isEditorView())closePresetSheetNow();
 const template=!!presetSheetState,token=navigationToken(selected),snapshot=sheetSnapshot(),linkedID=template?snapshot.characterId:directSheetID||token?.characterInstanceId||'',gm=isEditorView(),ready=!!linkedID&&snapshot?.characterId===linkedID;
 if(ready&&(sceneUI?.current==='sheet'||floatingSheet))rememberBestiarySheet(snapshot,template);
 const mechanics=$('characterMechanicsToggle');
 mechanics.hidden=!ready;
 if(characterTopbar.classList.contains('collection-tools')!==gm){
  characterTopbar.classList.toggle('collection-tools',gm);
  mechanics.innerHTML=gm?bestiaryIcon('edit'):'Настроить';
 }
 $('characterPersistentToggle').hidden=!gm||!ready;
 $('characterCenter').hidden=!ready||template||token?.characterInstanceId!==linkedID;
 $('characterFloatToggle').hidden=!gm||!ready||floatingSheet;
 if(ready&&floatingSheet)floatTitle.textContent=snapshot.instance.name;
 if(!gm||!ready||characterEditSession&&!template)inventoryCreator.close();
 const scrollOwner=characterPanel.closest('.inspector'),savedScrollTop=scrollOwner?.scrollTop;
 const preserveScroll=ready&&characterPanel.dataset.characterId===linkedID&&characterPanel.dataset.renderedTab===characterActiveTab;
 if(actionReferencePanel.openId&&actionReferencePanel.characterId!==linkedID)actionReferencePanel.close();
 if(!gm)characterSettingsOpen=false;
 if(actionTargetPicker.request?.action.characterId!==linkedID)actionTargetPicker.close();
 const loading=!!linkedID&&!ready&&(characterWatchReason==='pending'||characterWatchReason==='replaced'),retainDisplayed=!!token&&loading&&!!characterDisplayedID&&!$('characterSummary').hidden,deferInitial=!!token&&loading&&!characterDisplayedID;
 characterPanel.hidden=(!token&&!template&&!directSheetID)||deferInitial;
 characterPanel.inert=retainDisplayed||!!(characterEditSession||playerCharacterDraft)?.saving||!!characterTracePanel.pending;if(retainDisplayed)characterPanel.setAttribute('aria-busy','true');else characterPanel.removeAttribute('aria-busy');
 if(!token&&!template&&!directSheetID){
  characterArtwork.reset();showCharacterAvatar('','');releaseSheetThumbs('list');lastRenderedCharacterSnapshot=null;effectReferencePanel.close();closeInventoryDrawer();
  if(observedSectionTabs){sheetTabObserver.unobserve(observedSectionTabs);observedSectionTabs=null;}
  if(characterEditSession)releaseEditSession();if(playerCharacterDraft)releasePlayerEdit();
  characterDisplayedID='';characterActiveTab='';sheetEdit=false;characterSettingsOpen=false;characterMechanicsOpen=false;resetCharacterSearch();sheetDragContext=null;
  updateEditButtons();$('characterSettingsPanel').hidden=true;characterRecoveryToggle.hidden=true;return;
 }
 if(retainDisplayed||deferInitial){characterArtwork.reset();return;}
 refreshCharacterCombatNotice(ready?snapshot:null);
 const draft=characterEditSession||playerCharacterDraft;
 const canEditArtwork=ready&&canEditCharacterArtwork(snapshot);
 const avatarSource=ready?sheetAvatarSource(snapshot,draft):'';
 showCharacterAvatar(avatarSource,ready?snapshot.characterId:'');
 characterArtwork.sync(ready?snapshot:null,canEditArtwork);
 characterArtwork.syncAvatar(canEditArtwork||ready&&template&&!!draft,!!avatarSource);
 if(incremental&&ready&&!sheetEdit&&!characterEditSession&&!playerCharacterDraft
   &&characterPanel.dataset.characterId===linkedID&&characterPanel.dataset.renderedTab===characterActiveTab
   &&canPatchCharacterSnapshot(lastRenderedCharacterSnapshot,snapshot)
   &&patchCharacterLiveView(lastRenderedCharacterSnapshot,snapshot)){
  lastRenderedCharacterSnapshot=snapshot;
  return;
 }
 releaseSheetThumbs('list');
 if(!ready){closeInventoryDrawer();characterSearchResults=null;lastRenderedCharacterSnapshot=null;}
 if(characterDisplayedID!==linkedID){if(characterEditSession)releaseEditSession();if(playerCharacterDraft)releasePlayerEdit();characterDisplayedID=linkedID;characterSettingsOpen=false;characterMechanicsOpen=false;characterActiveTab='';sheetTabScroll=0;sheetEdit=false;resetCharacterSearch();$('characterMechanicsSection').open=false;}
 characterPanel.dataset.characterId=linkedID;

 const instance=ready?snapshot.instance:null;
 const unavailable=!!linkedID&&!ready&&['accessRevoked','unavailable','closed'].includes(characterWatchReason);$('characterUnavailable').hidden=!unavailable;$('characterPending').hidden=ready||unavailable;$('characterSummary').hidden=!ready;characterRecoveryToggle.hidden=!unavailable||!gm||!token;$('characterIdentitySection').hidden=true;$('characterLinkSection').hidden=!gm;$('characterTechnicalSection').hidden=!gm||!ready;$('characterMechanicsSection').hidden=true;if(!ready)$('characterSettingsPanel').hidden=!gm||!characterSettingsOpen;
 if(ready){
  const canManage=!!snapshot.permissions?.manage&&gm;
  $('editCharacterPreset').hidden=template||!canManage||!instance.presetId;
  $('characterMechanicsToggle').hidden=false;
  $('characterMechanicsSection').hidden=true;
  $('characterLinkSection').hidden=template||!gm;$('characterGM').hidden=!token;$('characterLinkSection').querySelector('summary').textContent=token?'Связь токена с персонажем':'Персонаж';
  $('characterTechnicalSection').hidden=template||!gm;
  $('characterName').textContent=$('characterName').title=characterDisplayTitle(snapshot.effective?.name||instance.name||'Без имени',snapshot.characterId);
  $('characterSubtitle').textContent=$('characterSubtitle').title=snapshot.effective?.description||'';
  if(document.activeElement!==$('characterDescription'))$('characterDescription').value=characterEditSession?.description??playerCharacterDraft?.description??snapshot.effective?.description??'';
  $('characterRenameRow').hidden=!snapshot.permissions?.edit;
  if(document.activeElement!==$('characterRename'))$('characterRename').value=characterEditSession?.name??playerCharacterDraft?.name??instance.name??'';
  $('characterTechnicalID').textContent=snapshot.characterId;
  $('characterTechnicalPreset').textContent=instance.presetId?`${snapshot.preset?.name||instance.presetId} (${instance.presetId})`:'Без пресета';
  $('characterTechnicalMechanics').textContent=instance.materialized?'Самостоятельная (materialized)':instance.presetId?'Следует шаблону':'Самостоятельная';
  $('characterTechnicalArtwork').textContent=snapshot.effective?.artwork?.source==='character'?'Собственный artwork':snapshot.effective?.artwork?.status==='missing'?'Artwork отсутствует':snapshot.effective?.artwork?.source==='preset'?'Artwork шаблона':'Placeholder';
  const view=editSnapshot(snapshot);
  const scope=sheetSavedScope();
  const config=view.sheetLayout||null,fingerprint=JSON.stringify(config);
  if(scope!==sheetScope||fingerprint!==sheetRulesetFingerprint){const changedScope=scope!==sheetScope;sheetScope=scope;sheetRulesetConfig=config;sheetRulesetFingerprint=fingerprint;sheetLayout=loadLayout(scope,config);if(changedScope)characterActiveTab='';selectedSheetSections.clear();sheetTabScroll=0;actionSectionScroll=0;}
  // Resolve the tab against the visible layout, including hide_empty tabs.
  const entries=sheetEntryList(view),full=buildSheet(sheetLayout,entries,sheetBuildOptions());
  const active=resolveSheetTab(full,characterActiveTab),revealActive=active!==characterActiveTab;
  characterActiveTab=active;
  const searchResults=characterSearching()?searchCharacterSheet(view,full,entries,characterSearchQuery):null;
  if(!searchResults){
   characterSearchResults=null;
   const placedKeys=full.tabs.find(tab=>tab.id===active)?.sections.flatMap(section=>section.items)||[];
   const needsStats=sheetEdit||placedKeys.some(key=>key.startsWith('stat:'));
   const needsActions=sheetEdit||placedKeys.some(key=>key.startsWith('action:'));
   if(needsStats){const visibleKeys=sheetEdit?null:new Set(placedKeys);renderCharacterStats(view,visibleKeys);renderCharacterResources(view,visibleKeys);}
   else{$('characterStats').replaceChildren();$('characterResources').replaceChildren();$('characterStatEditor').replaceChildren();$('characterResourceInitialEditor').replaceChildren();}
   if(needsActions)renderCharacterActions(view,sheetEdit?null:new Set(placedKeys));
   else{$('characterActions').replaceChildren();$('characterActionRemoveList').replaceChildren();}
  }
  renderSheetLayout(view,full,entries,revealActive,searchResults);if(!searchResults&&characterActiveTab==='inventory')renderCharacterInventory(view);updateEditButtons();

  if(!canManage){characterMechanicsOpen=false;}
  updateCharacterPanelMode();
 }
 fillCatalogSelect($('characterPreset'),characterCatalog.presets,characterCatalog.loading.has('presets')?'Загрузка…':'Выберите пресет');
 fillCatalogSelect($('characterRoster'),characterCatalog.roster,characterCatalog.loading.has('roster')?'Загрузка…':'Выберите персонажа');
 $('characterCreatePreset').disabled=!gm||!$('characterPreset').value;$('characterLink').disabled=!gm||!$('characterRoster').value;
 $('characterPresetMore').hidden=!gm||!characterCatalog.next.presets;$('characterPresetMore').disabled=characterCatalog.loading.has('presets');
 $('characterRosterMore').hidden=!gm||!characterCatalog.next.roster;$('characterRosterMore').disabled=characterCatalog.loading.has('roster');
 const saveCharacter=$('characterPersistentToggle'),saved=template||!!instance?.persistent;
 saveCharacter.classList.toggle('active',saved);
 saveCharacter.setAttribute('aria-pressed',String(saved));
 saveCharacter.title=saved?'Убрать из коллекции':'Сохранить в коллекции';
 saveCharacter.setAttribute('aria-label',saveCharacter.title);
 const location=$('characterLocation'),ctx=bestiary?.sheetContext;
 location.hidden=!gm||!ready||ctx?.id!==(template?presetSheetState.id:linkedID);
 if(!location.hidden)location.textContent=saved?(ctx.folder||'Коллекция'):'На сцене';
 // Snapshot updates replace action nodes; keep the current vertical scroll.
 if(ready){if(preserveScroll&&scrollOwner)scrollOwner.scrollTop=savedScrollTop;characterPanel.dataset.renderedTab=characterActiveTab;lastRenderedCharacterSnapshot=snapshot;}
}
function setTransitionsOpen(open){
 transitionsOpen=!!open&&isEditorView();
 if(transitionsOpen){sceneUI.show('transitions');mapTools.deactivate();obstacleEditor.deactivate();closeBestiary();closeObjectPresets();if(!mediaLibrary.picker)mediaLibrary.closePanel();inspectorFrame.classList.add('mobile-open');}
 $('transitionsTab').classList.toggle('active',transitionsOpen);$('transitionsTab').setAttribute('aria-pressed',String(transitionsOpen));
 document.querySelector('.inspector').classList.toggle('transitions-open',transitionsOpen);$('transitionsPanel').hidden=!transitionsOpen;
 if(!transitionsOpen&&sceneUI.current==='transitions')sceneUI.close();
 fillTransitionProperties();
}
$('transitionsTab').onclick=()=>{if(transitionsOpen||confirmLeaveEdit(()=>setTransitionsOpen(true)))setTransitionsOpen(!transitionsOpen);};
function focusTransitionPoint(id,key){
 if(transitionDraft||!state?.transitions?.[id])return;
 selectTransition(id,key);if(selectedTransition!==id||selectedTransitionKey!==key)return;navigateTransitionEndpoint(key);
}
function hasTransitionSelection(){return isEditorView()&&!!state?.transitions?.[selectedTransition];}
function updateInspectorState(incremental=false){renderCharacterPanel(incremental);const tokenVisible=(!!presetSheetState||!!directSheetID||!!navigationToken(selected))&&!characterPanel.hidden,heading=document.querySelector('.inspector .panel-heading');heading.hidden=tokenVisible;heading.textContent='СВОЙСТВА ОБЪЕКТА';const visible=transitionsOpen||tokenVisible||!!state?.elements?.[selectedElement]||isEditorView()&&!!state?.elementCatalog?.[selectedElement]||hasTransitionSelection();$('noSelection').hidden=visible;if(presetSheetState||directSheetID){$('elementProperties').hidden=true;$('groupAssetProperties').hidden=true;$('transitionProperties').hidden=true;}document.querySelector('.inspector').classList.toggle('has-selection',visible);inspectorFrame.classList.toggle('has-selection',visible);syncBestiarySheet();}
function elementRotationAllowed(element){return !!element;}
function cancelTransitionDraft(){transitionDraft=null;transitionCursor=null;if(drag?.type?.startsWith('transition'))drag=null;fillTransitionProperties();if(state)sceneTree.update(state,selectedElement,selectedTransition,isEditorView());dirty=true;}
function beginTransition(shape){
 if(!isEditorView()||transitionDraft||!confirmLeaveEdit(()=>beginTransition(shape)))return;
 setTransitionsOpen(true);obstacleEditor.deactivate();mapTools.deactivate();
 select(null);selectElement(null);selectedTransition='';
 transitionDraft={phase:'placingA',shape,endpointA:null,endpointB:null,direction:'bidirectional',showToPlayers:false,showName:false};
 transitionCursor=null;fillTransitionProperties();sceneTree.update(state,selectedElement,selectedTransition,true);
 canvas.focus();dirty=true;
 toast(shape==='rect'?'Поставьте точку A или потяните от угла, чтобы задать размер прямоугольника':'Поставьте точку A или потяните от центра, чтобы задать радиус');
}
function setAreaTool(kind,tool){
 if(!isEditorView())return;
 if(tool){
  areaTools[kind]=tool;
  if(obstacleEditor.active)obstacleEditor.deactivate();
  mapTools.deactivate();
  if(assetAreaTool)setAssetAreaTool(false);
 }
 walkableTool=kind==='movement'?tool:'';
 renderBoundsTool=kind==='render'?tool:'';
 areaEditor.setTool(kind,tool);
 if(tool){select(null);selectElement(null);selectedTransition='';transitionDraft=null;}
 sceneTree.update(state,selectedElement,selectedTransition,true);
 canvas.focus();dirty=true;
}
function setWalkableTool(tool){setAreaTool('movement',tool);}
function setRenderBoundsTool(tool){setAreaTool('render',tool);}
function syncCharacterWatch(){const id=state?.playerPreview?state.activeCharacterId:directSheetID||navigationToken(selected)?.characterInstanceId||(!isEditorView()&&navigationToken(state?.activeTokenId)?.characterInstanceId);if(id)characterWatch.watch(id);else characterWatch.unwatch();}
function select(id,keepBestiary=false,fromServer=false){
 if(id&&transitionDraft)return;
 if(!fromServer&&(presetSheetState||directSheetID||id!==selected)&&!confirmLeaveEdit(()=>select(id,keepBestiary)))return;
 closePresetSheetNow();
 directSheetID='';
 const showSheet=id&&!keepBestiary&&!fromServer&&!pendingActiveSwitch&&sheetAvailable(navigationToken(id),isEditorView(),state?.you?.id,state?.playerPreview,state?.activeTokenId);
 if(showSheet){bestiary.sheetContext=null;closeBestiary();closeObjectPresets();}
 const previous=selected;
 if(previous!==id)stopTokenControlContext();
 selected=id;
 if(!fromServer&&previous!==id&&isEditorView()){
  send({type:'activeToken',sceneId:state.scene.id,activeTokenId:id||'',previewRevision:state.previewRevision||0});
 }
 refreshVisionControls();
 if(id){
  const token=navigationToken(id);
  if(showSheet&&!mediaLibrary.picker)mediaLibrary.closePanel();
  if(token?.layerId)mediaSelectLayer(token.layerId);
  selectedAssets.clear();selectedElement=null;selectedTransition='';transitionDraft=null;
 }
 if(showSheet)sceneUI.show('sheet');
 else if(!id){sceneUI?.history.forgetSelection();if(sceneUI?.current==='sheet')sceneUI.selectionGone();}
 tokenRows.get(previous)?.classList.remove('selected');
 tokenRows.get(id)?.classList.add('selected');
 syncCharacterWatch();
 fillProperties();fillElementProperties();fillTransitionProperties();
 if(state)sceneTree.update(state,selectedElement,selectedTransition,isEditorView());
 dirty=true;
}
function canSelectAsset(id){
 const element=state?.elementCatalog?.[id]||state?.elements?.[id];
 return !!element&&!assetLocked(state,element);
}
function reconcileAssetSelection(){
 for(const id of selectedAssets)if(!canSelectAsset(id))selectedAssets.delete(id);
 if(selectedElement&&!selectedAssets.has(selectedElement))selectedElement=[...selectedAssets].at(-1)||null;
 if(drag?.type==='element'&&!canSelectAsset(drag.id)||drag?.type==='assetGroup'&&drag.elements.some(item=>!canSelectAsset(item.id)))drag=null;
}
function selectElement(id,group=null,properties=false){properties=properties||group?.length>1;if(id&&(transitionDraft||!canSelectAsset(id)))return;if(!confirmLeaveEdit(()=>selectElement(id,group,properties)))return;closePresetSheetNow();if(id&&!isEditorView())return;if(id){closeBestiary();closeObjectPresets();select(null);selectedTransition='';transitionDraft=null;}selectedAssets.clear();for(const key of group||(id?[id]:[]))selectedAssets.add(key);selectedElement=id;if(!id&&sceneUI?.current==='properties')sceneUI.selectionGone();if(id){
 if(properties)sceneUI.show('properties');
 else if(!mediaLibrary.opened)mediaLibrary.open();
 const item=state?.elementCatalog?.[id]||state?.elements?.[id];if(item){
  mediaSelectLayer(item.layerId);
  if(!properties&&(!sceneTree.expandedFloors.has(item.floorId)||sceneTree.collapsedLayers.has(item.layerId))){
   sceneTree.expandedFloors.add(item.floorId);sceneTree.collapsedLayers.delete(item.layerId);sceneTree.rebuild();
  }
  if(!properties)sceneTree.elementRows.get(id)?.scrollIntoView({block:'nearest'});
  mediaLibrary.keyArea='map';
 }
}
mediaMarkLayer();fillProperties();fillElementProperties();fillTransitionProperties();if(state)sceneTree.update(state,selectedElement,selectedTransition,isEditorView());dirty=true;}
function selectTransition(id,key=''){if(id&&transitionDraft)return;if(id&&!isEditorView())return;if(!confirmLeaveEdit(()=>selectTransition(id,key)))return;if(id){closeBestiary();closeObjectPresets();}select(null);selectedAssets.clear();selectedElement=null;transitionDraft=null;selectedTransition=id||'';selectedTransitionKey=key;if(id&&!transitionsOpen)sceneUI.show('properties');fillProperties();fillElementProperties();fillTransitionProperties();if(state)sceneTree.update(state,selectedElement,selectedTransition,isEditorView());dirty=true;}
function setFloor(id,preserveTransition=false,view=currentViewRegion()){
 if(!state?.floors?.[id]||!isEditorView()||id===currentFloorID)return;
 pendingGeometry=null;
 if(npcManager.opened)npcManager.close();
 areaEditor.floorChanged();obstacleEditor.checkpointChain?.();objectPointer=null;hideAreaInspection();objectPresentation.pointer(null,0,0,false);
 if(!preserveTransition&&!transitionDraft){select(null);selectElement(null);selectedTransition='';}
 const region=boundedRegion(view);
 if(send({type:'view',sceneId:state.scene.id,viewFloorId:id,region})){regionInFlight=true;return true;}
}
function focusElement(element){if(!element||!state?.elementCatalog?.[element.id])return;selectElement(element.id);const t=element.transform,angle=t.rotation*Math.PI/180,width=Math.abs(t.width*Math.cos(angle))+Math.abs(t.height*Math.sin(angle)),height=Math.abs(t.width*Math.sin(angle))+Math.abs(t.height*Math.cos(angle)),fitScale=Math.max(.015,Math.min(4,(viewport.w-100)/Math.max(1,width),(viewport.h-100)/Math.max(1,height)));camera.scale=Math.min(camera.scale,fitScale);camera.x=t.x+t.width/2-viewport.w/(2*camera.scale);camera.y=t.y+t.height/2-viewport.h/(2*camera.scale);scheduleViewportSave();if(element.floorId!==currentFloorID)setFloor(element.floorId,true);else ensureSceneRegion(currentViewRegion());dirty=true;}
function fillProperties(){
 const source=navigationToken(selected),t=source?{...source,...drafts.get(selected)}:null,gm=isEditorView();$('properties').hidden=!t||!gm;updateInspectorState();if(!t||!gm){mapTools.refreshToken();return;}
 $('tokenSize').value=t.size;$('tokenOpacity').value=t.opacity??1;$('tokenHidden').checked=t.hidden;
 const ownerList=$('tokenOwners'),owners=new Set(t.ownerIds||[]);ownerList.replaceChildren();
 const players=Object.values(state.members).filter(member=>!isGM(member)&&(!member.revoked||owners.has(member.id)));
 if(!players.length){const empty=document.createElement('p');empty.className='muted';empty.textContent='В сцене пока нет игроков';ownerList.append(empty);}
 for(const member of players){const label=document.createElement('label');label.className='token-owner-option';const input=document.createElement('input');input.type='checkbox';input.checked=owners.has(member.id);input.onchange=()=>{const next=new Set(navigationToken(selected)?.ownerIds||[]);if(input.checked)next.add(member.id);else next.delete(member.id);drafts.set(selected,'ownerIds',[...next]);commitTokenProperties();};const text=document.createElement('span');text.textContent=member.name;label.append(input,text);ownerList.append(label);}
 for(const el of $('properties').querySelectorAll('input'))el.disabled=false;
 mapTools.refreshToken();
}
function fillElementProperties(){const group=selectedAssetElements(),multi=group.length>1;$('groupAssetProperties').hidden=!isEditorView()||!multi;if(multi&&isEditorView()){ $('elementProperties').hidden=true;$('groupAssetCount').textContent=`Выбрано: ${group.length}`;const opacity=$('groupAssetOpacity');if(document.activeElement!==opacity)opacity.value=group.reduce((v,e)=>Math.min(v,e.opacity),1);updateInspectorState();return;}const loaded=state?.elements?.[selectedElement],source=isEditorView()?previewElement(loaded||state?.elementCatalog?.[selectedElement],elementPreviewTransforms(state?.scene?.id,positionOutbox?.data.queue,drag)):null;$('elementProperties').hidden=!source;updateInspectorState();if(!source)return;const draft=elementDrafts.get(selectedElement),element={...source,...draft},t={...source.transform,...draft};$('elementName').value=element.name;$('elementX').value=t.x;$('elementY').value=t.y;$('elementWidth').value=t.width;$('elementHeight').value=t.height;$('elementRotation').value=t.rotation;$('elementOpacity').value=element.opacity;$('elementVisible').checked=element.visible;$('elementLocked').checked=element.locked;$('elementLayer').replaceChildren();for(const layer of orderedLayers(state,element.floorId).filter(layer=>layer.kind==='visual')){const option=document.createElement('option');option.value=layer.id;option.textContent=layer.name;$('elementLayer').append(option);}$('elementLayer').value=element.layerId;elementOffscreenNote.hidden=!!loaded;for(const id of ['elementX','elementY','elementWidth','elementHeight','elementRotation'])$(id).disabled=!loaded;for(const id of ['elementName','elementOpacity','elementLayer','elementVisible','elementLocked','deleteElement'])$(id).disabled=false;$('duplicateElement').disabled=!loaded;const objectSettings=$('editSelectedObject');objectSettings.hidden=!element.interaction;objectSettings.textContent=loaded&&!loaded.assetId?'Настроить объект / назначить изображение':'Настроить объект';}
function transitionForInspector(){return transitionDraft||state?.transitions?.[selectedTransition]||null;}
function fillTransitionProperties(){if(transitionsOpen){if(!isEditorView()){transitionsOpen=false;$('transitionsPanel').hidden=true;document.querySelector('.inspector').classList.remove('transitions-open');$('transitionsTab').classList.remove('active');$('transitionsTab').setAttribute('aria-pressed','false');}else transitionsPanel.render(state,selectedTransition,selectedTransitionKey,!!transitionDraft);}const transition=isEditorView()&&!transitionDraft?state?.transitions?.[selectedTransition]:null;$('transitionProperties').hidden=!transition;const hint=$('noSelection').querySelector('p');hint.textContent=!transitionDraft?'Выберите элемент сцены':transitionDraft.phase==='placingA'?'Поставьте точку A. Esc — отмена':transitionDraft.phase==='placingB'?'Поставьте точку B. Esc — отмена':'Создаём переход…';updateInspectorState();if(!transition)return;const a=transition.endpointA,b=transition.endpointB,nameDraft=transitionPropertyDrafts.get(selectedTransition);$('transitionName').value=nameDraft.name??transition.name??'';$('transitionShowName').textContent=transition.showName?'Скрыть названия':'Показать названия';$('transitionShowName').classList.toggle('active',!!transition.showName);$('transitionShowName').setAttribute('aria-pressed',String(!!transition.showName));$('transitionDirection').value=transition.direction||'bidirectional';$('transitionShowPlayers').checked=!!transition.showToPlayers;$('transitionShowPlayers').indeterminate=!!transition.visibleEndpoint;for(const [select,endpoint]of [[$('transitionFloorA'),a],[$('transitionFloorB'),b]]){select.replaceChildren();for(const floor of orderedFloors(state)){const option=document.createElement('option');option.value=floor.id;option.textContent=floor.name;select.append(option);}select.value=endpoint?.floorId||currentFloorID;select.disabled=!endpoint;}$('transitionRadiusA').value=a?.radius??'';$('transitionRadiusB').value=b?.radius??'';$('transitionRadiusA').disabled=!a||a.shape==='rect';$('transitionRadiusB').disabled=!b||b.shape==='rect';$('transitionGoA').disabled=!a;$('transitionGoB').disabled=!b;}
function currentTransitionEndpoint(key){return transitionForInspector()?.[key]||null;}
function cloneTransitionEndpoint(endpoint){return endpoint?{...endpoint,position:{...endpoint.position}}:endpoint;}
function transitionPosition(_floorId,position){return {...position};}
function navigateTransitionEndpoint(key){selectedTransitionKey=key;const endpoint=currentTransitionEndpoint(key);if(!endpoint)return;camera.x=endpoint.position.x-viewport.w/(2*camera.scale);camera.y=endpoint.position.y-viewport.h/(2*camera.scale);scheduleViewportSave();if(endpoint.floorId!==currentFloorID)setFloor(endpoint.floorId,true);else ensureSceneRegion(currentViewRegion());fillTransitionProperties();dirty=true;}
function sameEndpoint(a,b){
 if(!a||!b||a.floorId!==b.floorId||a.position.x!==b.position.x||a.position.y!==b.position.y||(a.shape||'circle')!==(b.shape||'circle'))return false;
 return a.shape==='rect'?a.width===b.width&&a.height===b.height&&(a.rotation||0)===(b.rotation||0):a.radius===b.radius;
}
function resolveCreatedTransition(){if(!transitionDraft||transitionDraft.phase!=='awaitingCreate')return;const prior=new Set(transitionDraft.priorIds||[]),found=Object.values(state?.transitions||{}).find(item=>!prior.has(item.id)&&sameEndpoint(item.endpointA,transitionDraft.endpointA)&&sameEndpoint(item.endpointB,transitionDraft.endpointB));if(found){selectedTransition=found.id;selectedTransitionKey='endpointB';transitionDraft=null;transitionCursor=null;}}
function setTransitionsVisibility(visible){
 if(!isEditorView()||transitionDraft||!queueCommand('transitionVisibility',{transitionVisibility:visible}))return;
 reconcileTransitions(state,[{type:'transitionVisibility',sceneId:state.scene.id,transitionVisibility:visible}]);
 fillTransitionProperties();dirty=true;
}
function updateTransition(id,properties){
 if('showToPlayers' in properties&&!('visibleEndpoint' in properties))properties={...properties,visibleEndpoint:''};
 const transition=state?.transitions?.[id];if(!transition||!isEditorView())return false;if(Object.entries(properties).every(([field,value])=>sameValue(transition[field],value))){transitionPropertyDrafts.confirm(id,properties);return true;}const next={...transition,...properties,id};state.transitions[id]=next;if(!queueCommand('transitionUpdate',{transition:next})){state.transitions[id]=transition;return false;}if(journal.enabled('debug'))diag('debug','transition.updated',{scene:state.scene.id,transition:id,radius_a:next.endpointA?.radius,radius_b:next.endpointB?.radius});fillTransitionProperties();sceneTree.update(state,selectedElement,selectedTransition,true);dirty=true;return true;}
$('transitionGoA').onclick=()=>navigateTransitionEndpoint('endpointA');
$('transitionGoB').onclick=()=>navigateTransitionEndpoint('endpointB');
$('transitionName').oninput=()=>{const id=selectedTransition,value=$('transitionName').value.slice(0,120);transitionPropertyDrafts.set(id,'name',value);clearTimeout(transitionNameTimer);transitionNameTimer=setTimeout(()=>updateTransition(id,{name:value}),FORM_AUTOSAVE_DELAY);};
$('transitionName').onchange=()=>{const value=$('transitionName').value.slice(0,120);transitionPropertyDrafts.set(selectedTransition,'name',value);clearTimeout(transitionNameTimer);transitionNameTimer=null;updateTransition(selectedTransition,{name:value});};
$('transitionShowName').onclick=()=>{const transition=state?.transitions?.[selectedTransition];if(transition)updateTransition(selectedTransition,{showName:!transition.showName});};
$('transitionShowPlayers').onchange=()=>updateTransition(selectedTransition,{showToPlayers:$('transitionShowPlayers').checked});
$('transitionDirection').onchange=()=>updateTransition(selectedTransition,{direction:$('transitionDirection').value});
for(const [key,floorControl,radiusControl]of [['endpointA',$('transitionFloorA'),$('transitionRadiusA')],['endpointB',$('transitionFloorB'),$('transitionRadiusB')]]){floorControl.onchange=()=>{const transition=state?.transitions?.[selectedTransition],endpoint=transition?.[key];if(endpoint)updateTransition(selectedTransition,{[key]:{...endpoint,floorId:floorControl.value,position:{...endpoint.position}}});};radiusControl.onchange=()=>{const transition=state?.transitions?.[selectedTransition],endpoint=transition?.[key];if(endpoint)updateTransition(selectedTransition,{[key]:{...endpoint,radius:Math.max(8,Number(radiusControl.value)||8)}});};}
$('transitionProperties').onsubmit=e=>e.preventDefault();
$('deleteTransition').onclick=()=>{const transition=state?.transitions?.[selectedTransition];if(transition&&confirm('Удалить переход?')){queueCommand('transitionDelete',{transition:{id:transition.id}});selectTransition(null);}};
$('properties').onsubmit=e=>{e.preventDefault();commitTokenProperties();};
$('delete').onclick=()=>{if(selected)queueCommand('delete',{token:{id:selected}});select(null);};
$('characterPreset').onchange=renderCharacterPanel;
$('characterRoster').onchange=renderCharacterPanel;
$('characterPresetMore').onclick=()=>characterCatalog.more('presets').catch(error=>toast(error.message));
$('characterCreatePreset').onclick=()=>{const token=state?.tokens?.[selected],presetId=$('characterPreset').value;if(token&&presetId&&isEditorView())queueCommand('characterCreate',{sceneId:state.scene.id,tokenId:token.id,presetId});};
$('characterLink').onclick=()=>{const token=state?.tokens?.[selected],characterId=$('characterRoster').value;if(token&&characterId&&isEditorView())queueCommand('characterLink',{sceneId:state.scene.id,tokenId:token.id,characterId});};
$('characterPersistentToggle').onclick=()=>{
 const snapshot=sheetSnapshot();
 if(!snapshot||!isEditorView())return;
 const id=presetSheetState?.id||snapshot.characterId,preset=!!presetSheetState;
 const toggle=()=>bestiary.actions.persistence(id,preset);
 if(confirmLeaveEdit(toggle))toggle();
};
$('characterRosterMore').onclick=()=>characterCatalog.more('roster').catch(error=>toast(error.message));
$('characterActionAdd').onchange=()=>{$('characterActionAddButton').disabled=!$('characterActionAdd').value;};
$('characterActionAddButton').onclick=()=>assignActionToEdit($('characterActionAdd').value);
$('characterActionMore').onclick=()=>characterCatalog.more('actions').catch(error=>toast(error.message));
async function removeCharacterParameter(snapshot,id,name){
 if(!snapshot?.permissions?.manage||!isEditorView()||!confirm(`Убрать «${name}» только у этого персонажа? Значение будет удалено.`)||!confirmMechanicalEdit(snapshot))return;
 const linkedActions=Object.values(snapshot.actions||{}).filter(action=>(action.rolls||[]).some(roll=>roll.modifierStat===id)).map(action=>action.name||action.id);if(linkedActions.length&&!confirm(`Этот параметр используется в бросках действий: ${linkedActions.join(', ')}. После удаления модификатор станет недоступен. Продолжить?`))return;
 const key=`${snapshot.characterId}/${id}`;clearTimeout(characterStatTimers.get(key));characterStatTimers.delete(key);
 if(await queueConfigured('characterParameterRemove',{characterId:snapshot.characterId,statId:id},1))characterDrafts.confirm(snapshot.characterId,{[id]:characterDrafts.get(snapshot.characterId)[id]});
}
function updateCharacterParameterOptions(snapshot=sheetSnapshot()){
 if(!snapshot)return;
 const selection=$('characterParameterSelect'),previous=selection.value,kind=$('characterParameterKind').value,query=$('characterParameterSearch').value.trim().toLocaleLowerCase('ru');
 const existing=new Set([...Object.keys(snapshot.effective?.stats||{}),...Object.keys(snapshot.effective?.resources||{})]);
 const definitions={...(resourceDefinitionRegistry||{}),...(snapshot.statDefinitions||{})};
 const available=Object.values(definitions).filter(d=>d.type!=='number'&&!existing.has(d.id)&&(kind==='all'||kind==='stat')&&`${d.name||''} ${d.id}`.toLocaleLowerCase('ru').includes(query)).sort((a,b)=>(a.name||a.id).localeCompare(b.name||b.id,'ru'));
 selection.replaceChildren();for(const def of available){const option=document.createElement('option');option.value=def.id;option.textContent=`${def.name||def.id} · Характеристика${def.kind==='resource'?' · отслеживаемая':''}`;selection.append(option);}
 if(available.some(d=>d.id===previous))selection.value=previous;
 selection.disabled=!available.length;
 const action=$('characterExistingAction'),old=action.value;action.replaceChildren();const actions=Object.values(actionDefinitionRegistry||{}).filter(a=>a.v04&&!characterEditSession?.actionIds.includes(a.id)&&`${a.name||a.id} ${a.id}`.toLocaleLowerCase('ru').includes(query));for(const a of actions){const o=document.createElement('option');o.value=a.id;o.textContent=a.name||a.id;action.append(o);}if(actions.some(a=>a.id===old))action.value=old;
 $('characterExistingActionLabel').hidden=kind!=='action';selection.closest('label').hidden=kind==='action';
 $('characterParameterValueLabel').hidden=kind==='action';$('characterParameterBooleanRow').hidden=kind==='action';
 selection.required=kind!=='action';$('characterParameterAdd').querySelector('[type=submit]').disabled=kind==='action'?!actions.length:!available.length;
 if(kind!=='action')updateCharacterParameterValue();
}
function updateCharacterParameterValue(newDefinition=false){
 const prefix=newDefinition?'characterParameterNew':'characterParameter',definition=newDefinition?{type:$('characterParameterNewType').value,kind:$('characterParameterNewKind').value==='resource'?'resource':''}:(resourceDefinitionRegistry?.[$('characterParameterSelect').value]||sheetSnapshot()?.statDefinitions?.[$('characterParameterSelect').value]);
 const type=definition?.type||'integer',input=$(prefix+'Value'),bool=$(prefix+'BooleanRow');
 input.type=type==='string'?'text':'number';input.step=type==='number'?'any':'1';input.hidden=type==='boolean';bool.hidden=type!=='boolean';
 $(prefix+'ValueLabel').firstChild.textContent=(definition?.kind==='resource'?'Исходное значение':'Значение');
 if(type==='boolean')return;
 if(type==='string'&&input.value==='0')input.value='';
}
function clearCharacterParameterDraft(newDefinition){
 $('characterParameterSearch').value='';
 if(!newDefinition)return;
 $('characterParameterNew').open=false;$('characterParameterName').value='';$('characterParameterNewID').value='';$('characterParameterNewValue').value='0';$('characterParameterNewBoolean').checked=false;
}
async function refreshResourceDefinitions(){
 try{const definitions=await loadDefinitions();resourceDefinitionRegistry=definitions.effective?.stats||{};actionDefinitionRegistry=definitions.effective?.actions||{};if(sheetSnapshot())renderCharacterPanel();}
 catch(error){toast(`Не удалось получить определения: ${error.message}`);}
}
$('characterParameterKind').onchange=()=>updateCharacterParameterOptions();
$('characterParameterSearch').oninput=()=>updateCharacterParameterOptions();
$('characterParameterSelect').onchange=()=>updateCharacterParameterValue();
$('characterParameterNewType').onchange=()=>updateCharacterParameterValue(true);
$('characterParameterNewKind').onchange=()=>updateCharacterParameterValue(true);
$('characterParameterAdd').onsubmit=e=>{
 e.preventDefault();const d=characterEditSession;if(!d)return;
 if($('characterParameterKind').value==='action'){
  const id=$('characterExistingAction').value;if(!id||d.actionIds.includes(id))return;
  assignActionToEdit(id);return;
 }
 const id=$('characterParameterSelect').value,definition=resourceDefinitionRegistry?.[id]||sheetSnapshot()?.statDefinitions?.[id];if(!definition)return;
 try{const value=statValueFromInput(definition.type,$('characterParameterValue').value,$('characterParameterBoolean').checked);
  if(definition.kind==='resource'){d.resourceInitial[id]=value;d.resourceCurrent[id]=value;}else d.stats[id]=value;
  addEditPlacement(`stat:${id}`);renderCharacterPanel();
 }catch(error){toast(error.message);}
};
$('characterParameterNew').onkeydown=e=>{if(e.key==='Enter'&&e.target instanceof HTMLInputElement){e.preventDefault();$('characterParameterCreate').click();}};
$('characterParameterCreate').onclick=()=>{
 const d=characterEditSession;if(!d||d.presetBase)return;
 const name=$('characterParameterName').value.trim(),id=$('characterParameterNewID').value.trim()||name.toLowerCase().replace(/\s+/g,'_');
 if(!name||!id){toast('Укажите название и технический ID');return;}
 if((resourceDefinitionRegistry?.[id])||d.definitions.some(x=>x.id===id)){toast('Этот ID уже существует');return;}
 try{
  const type=$('characterParameterNewType').value;
  const value=statValueFromInput(type,$('characterParameterNewValue').value,$('characterParameterNewBoolean').checked);
  const tracked=$('characterParameterNewKind').value==='resource';
  d.definitions.push({id,name,type,...(tracked?{kind:'resource'}:{})});
  if(tracked){d.resourceInitial[id]=value;d.resourceCurrent[id]=value;}else d.stats[id]=value;
  addEditPlacement(`stat:${id}`);
  $('characterParameterNew').open=false;renderCharacterPanel();
 }catch(error){toast(error.message);}
};
updateCharacterParameterValue(true);
$('characterDescription').oninput=()=>{const d=characterEditSession||playerCharacterDraft;if(d){d.description=$('characterDescription').value;updateEditButtons();}};
$('characterRename').oninput=()=>{if(characterEditSession||playerCharacterDraft){(characterEditSession||playerCharacterDraft).name=$('characterRename').value;updateEditButtons();}};$('characterRename').onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();$('characterRename').blur();}};
async function uploadCharacterArtwork(characterId,file,signal){
 const query=new URLSearchParams({session:credentials.session,kind:'avatar',characterId,stage:'1',filename:file.name});
 const result=await api(`/api/upload?${query}`,file,true,signal);
 return result.id;
}
async function pickCharacterArtwork(characterId,avatar){
 const restricted=!isEditorView(),variant=avatar?'avatar.png':'artwork.png';
 const result=await mediaLibrary.openPicker({
  title:avatar?'Аватар персонажа':'Артворк персонажа',variant,restricted,
  list:signal=>mediaRequest(avatar?'/available':'/available?portrait=1',undefined,signal),
  image:(file,part,signal)=>fetchObjectImagePart({asset:{id:file.assetId},sheet:true},part==='thumb'?'media-thumb.png':variant,signal),
  onLocalFile:async(file,signal)=>({id:await uploadCharacterArtwork(characterId,file,signal)})
 });
 return result?.asset?.id||result?.file?.assetId||'';
}
function characterArtworkIdentity(){
 const d=characterEditSession||playerCharacterDraft,snapshot=sheetSnapshot();
 const source=sheetAvatarSource(snapshot,d);
 return {
  name:d.name,description:d.description,source,avatar:characterAvatarMedia.id===source&&!$('characterAvatar').hidden?characterAvatarMedia.url:'',
  generated:avatarKey('',snapshot.instance.appearance),
  presetAvatar:snapshot.presetArtwork?.assetId||'',
  canRestore:!snapshot.presetMode&&!!snapshot.preset,
  inheritsAvatar:snapshot.instance.avatarAssetId==null&&!snapshot.instance.artworkPath,
  setPresetAvatar:d.presetBase?value=>{
   if(characterEditSession!==d)return;
   d.avatarFile=value instanceof File?value:null;
   d.selectedMediaAsset=typeof value==='string'?value:'';
   d.placeholderAvatar=value==='';
   renderCharacterPanel();
  }:null
 };
}


function rememberElementField(id,field){const element=state?.elements?.[selectedElement]||state?.elementCatalog?.[selectedElement];if(!element)return;const control=$(id);let value=control.type==='checkbox'?control.checked:control.type==='number'||control.type==='range'?Number(control.value):control.value;if(field==='layerId'){const layer=state.layers[value];if(!layer)return;elementDrafts.set(element.id,'floorId',layer.floorId);}elementDrafts.set(element.id,field,value);}
function commitElementProperties(id=selectedElement){clearTimeout(elementAutosaveTimer);elementAutosaveTimer=null;const loaded=state?.elements?.[id],element=previewElement(loaded||state?.elementCatalog?.[id],elementPreviewTransforms(state?.scene?.id,positionOutbox?.data.queue,drag));if(!element||!isEditorView()||!$('elementProperties').checkValidity())return;const draft={...elementDrafts.get(id)},properties={},transform={},unchanged={},unavailable={};for(const [field,raw] of Object.entries(draft)){const transformField=field in element.transform;if(transformField&&!loaded){unavailable[field]=raw;continue;}const value=field==='name'?String(raw).trim():raw,base=transformField?element.transform[field]:element[field],type=transformField?'elementTransform':'elementUpdate',box=transformField?positionOutbox:outbox;if(value!==raw)elementDrafts.set(id,field,value);if(base===value)unchanged[field]=value;else if(!commandAlreadyQueued(box,type,id,field,value))(transformField?transform:properties)[field]=value;}if(Object.keys(unavailable).length)elementDrafts.confirm(id,unavailable);if(Object.keys(unchanged).length)elementDrafts.confirm(id,unchanged);if(Object.keys(properties).length)queueCommand('elementUpdate',{element:{id},elementProperties:properties});if(Object.keys(transform).length)queueTransform('elementTransform',{element:{id,transform:{...element.transform,...transform}}});if(!Object.keys(properties).length&&!Object.keys(transform).length&&id===selectedElement)fillElementProperties();}
function scheduleElementProperties(id=selectedElement){clearTimeout(elementAutosaveTimer);elementAutosaveTimer=setTimeout(()=>commitElementProperties(id),FORM_AUTOSAVE_DELAY);}
for(const [id,field] of [['elementName','name'],['elementX','x'],['elementY','y'],['elementWidth','width'],['elementHeight','height'],['elementRotation','rotation'],['elementOpacity','opacity'],['elementLayer','layerId'],['elementVisible','visible'],['elementLocked','locked']]){const control=$(id);control.addEventListener('input',()=>{rememberElementField(id,field);scheduleElementProperties();dirty=true;});control.addEventListener('change',()=>{rememberElementField(id,field);commitElementProperties();dirty=true;});control.addEventListener('blur',()=>commitElementProperties());}
$('elementProperties').onsubmit=e=>{e.preventDefault();commitElementProperties();};
$('editSelectedObject').onclick=()=>{const e=state?.elements?.[selectedElement]||state?.elementCatalog?.[selectedElement];if(e?.interaction)openObjectEditor(e.id);};
function selectedAssetElements(){const transforms=elementPreviewTransforms(state?.scene?.id,positionOutbox?.data.queue,drag);return [...selectedAssets].map(id=>previewElement(state?.elements?.[id]||state?.elementCatalog?.[id],transforms)).filter(e=>e&&e.floorId===currentFloorID&&!assetLocked(state,e));}
function setAssetAreaTool(active){if(active){obstacleEditor.deactivate();mapTools.deactivate();}assetAreaTool=active;const button=$('assetAreaTool');button.classList.toggle('active',active);button.setAttribute('aria-pressed',String(active));canvas.classList.toggle('is-asset-area',active);}
$('assetAreaTool').onclick=()=>{if(!isEditorView())return;if(assetAreaTool){setAssetAreaTool(false);return;}if(transitionDraft)cancelTransitionDraft();if(walkableTool)setWalkableTool('');if(renderBoundsTool)setRenderBoundsTool('');setAssetAreaTool(true);canvas.focus();};
function chooseAssets(ids){const unique=[...new Set(ids)].filter(canSelectAsset);selectElement(unique.at(-1)||null,unique);}
function queueAssetBatch(type,payloads){
 if(payloads.length>1){
  if(!isEditorView()||payloads.length>8192){toast('Группа недоступна или превышает лимит');return false;}
  return queueCommand('editorElements',{editorElements:payloads.map(p=>({operation:type,id:p.copyElementId||p.element.id,transform:p.element.transform,zOrder:p.copyElementZOrder,opacity:p.elementProperties?.opacity}))});
 }
 const box=type==='elementTransform'?positionOutbox:outbox;if(stopped||!box||!isEditorView()||!state?.scene?.id){diag('warn','command.batch_not_queued',{operation:type,count:payloads.length,reason:stopped?'recovery_stopped':!box?'outbox_unavailable':!isEditorView()?'editor_unavailable':'scene_unavailable'});return false;}if(journal.enabled('debug','map'))diag('debug','element.batch_intent',{operation:type,count:payloads.length,scene:state.scene.id});try{box.enqueueMany(payloads.map(p=>({type,...p,sceneId:state.scene.id})));return true;}catch(e){fatal('Не удалось сохранить группу команд в браузере','outbox.write_failed',e);return false;}}
function deleteSelectedAssets(){if(!isEditorView())return;if(queueAssetBatch('elementDelete',[...selectedAssets].map(id=>({element:{id}}))))selectElement(null);}
$('deleteElement').onclick=deleteSelectedAssets;
$('groupAssetDelete').onclick=deleteSelectedAssets;
$('groupAssetOpacity').onchange=()=>{const opacity=Number($('groupAssetOpacity').value);queueAssetBatch('elementUpdate',selectedAssetElements().map(e=>({element:{id:e.id},elementProperties:{opacity}})));};
$('groupAssetRotate').onclick=()=>{const group=selectedAssetElements(),angle=Number($('groupAssetAngle').value);if(group.length<2||!Number.isFinite(angle))return;const transforms=transformGroup(group,groupBounds(group),0,0,angle);queueAssetBatch('elementTransform',transforms.map(element=>({element})));$('groupAssetAngle').value=0;dirty=true;};
function copyAssets(){const group=[...selectedAssets].map(id=>state?.elements?.[id]||state?.elementCatalog?.[id]);if(!group.length)return false;if(group.some(e=>!e)){assetClipboard=null;return false;}assetClipboard={sceneId:state.scene.id,elements:group.map(e=>({id:e.id,name:e.name,layerId:e.layerId,zOrder:e.zOrder,transform:{...e.transform}})),offset:0};return true;}
function pasteAssets(){if(!isEditorView()||assetClipboard?.sceneId!==state?.scene?.id)return false;const source=assetClipboard.elements;if(source.some(e=>{const current=state.elements?.[e.id]||state.elementCatalog?.[e.id];return !current||current.layerId!==e.layerId||!state.layers?.[e.layerId];})){toast('Исходные изображения удалены или перенесены в другой слой');return false;}const offset=30*++assetClipboard.offset,top=new Map(),payloads=[];for(const e of Object.values(state.elementCatalog||state.elements||{}))top.set(e.layerId,Math.max(top.get(e.layerId)??0,e.zOrder));for(const e of [...source].sort((a,b)=>a.zOrder-b.zOrder||a.id.localeCompare(b.id))){const zOrder=(top.get(e.layerId)??0)+1;top.set(e.layerId,zOrder);payloads.push({copyElementId:e.id,copyElementZOrder:zOrder,element:{name:e.name,transform:{...e.transform,x:e.transform.x+offset,y:e.transform.y+offset}}});}return queueAssetBatch('elementCreate',payloads);}
$('groupAssetDuplicate').onclick=()=>{if(copyAssets())pasteAssets();};
$('duplicateElement').onclick=()=>{const element=state?.elements?.[selectedElement];if(!element)return;queueCommand('elementCreate',{copyElementId:element.id,element:{name:`${element.name} копия`,transform:{...element.transform,x:element.transform.x+30,y:element.transform.y+30}}});};
function addToken(character={},x=camera.x+viewport.w/(2*camera.scale),y=camera.y+viewport.h/(2*camera.scale)){const {ownerIds=[],...payload}=character;const queued=queueCommand('create',{...payload,token:{floorId:currentFloorID,x,y,rotation:0,color:defaultTokenColor,opacity:1,ownerIds,hidden:false}});if(!queued)toast('Дождитесь подключения к серверу');return queued;}
let tokenCatalogKind='roster',tokenCatalogSelection='',tokenCatalogAnchor=null,tokenCatalogAvatarObserver=null;
function tokenCatalogItems(){return tokenCatalogKind==='presets'?characterCatalog.presets:characterCatalog.roster;}
function clearTokenCatalogAvatars(){tokenCatalogAvatarObserver?.disconnect();tokenCatalogAvatarObserver=null;for(const image of $('tokenCatalogList').querySelectorAll('.token-catalog-avatar img')){image._avatarController?.abort();if(image.src.startsWith('blob:'))URL.revokeObjectURL(image.src);}}
async function loadTokenCatalogAvatar(image,assetID){
 if(!assetID||!image.isConnected)return;image._avatarController?.abort();if(image.src.startsWith('blob:'))URL.revokeObjectURL(image.src);image.removeAttribute('src');image.hidden=true;image.nextElementSibling.hidden=false;
 const controller=new AbortController();image._avatarController=controller;try{const blob=await loadDefinitionAvatar(assetID,controller.signal);if(controller.signal.aborted||!image.isConnected||image.dataset.avatarAsset!==assetID)return;image.src=URL.createObjectURL(blob);image.hidden=false;image.nextElementSibling.hidden=true;}catch{}finally{if(image._avatarController===controller)image._avatarController=null;}
}
function renderTokenCreateOptions(){
 const picker=$('tokenCatalogPicker');if(!picker||picker.hidden)return;
 const query=$('tokenCatalogSearch').value.trim().toLocaleLowerCase(),items=tokenCatalogItems().filter(item=>`${item.name||''} ${item.id||''} ${item.kind||''}`.toLocaleLowerCase().includes(query));
 $('tokenCatalogRosterTab').classList.toggle('active',tokenCatalogKind==='roster');$('tokenCatalogRosterTab').setAttribute('aria-selected',String(tokenCatalogKind==='roster'));
 $('tokenCatalogPresetsTab').classList.toggle('active',tokenCatalogKind==='presets');$('tokenCatalogPresetsTab').setAttribute('aria-selected',String(tokenCatalogKind==='presets'));
 const list=$('tokenCatalogList');clearTokenCatalogAvatars();list.replaceChildren();
 for(const item of items){const row=document.createElement('button');row.type='button';row.className='token-catalog-row';row.dataset.catalogId=item.id;row.setAttribute('role','option');row.setAttribute('aria-selected',String(item.id===tokenCatalogSelection));const avatar=document.createElement('span');avatar.className='token-catalog-avatar';avatar.dataset.avatarAsset=avatarKey(item.avatarAssetId,item.appearance);const image=document.createElement('img');image.alt='';image.hidden=true;image.dataset.avatarAsset=avatar.dataset.avatarAsset;const fallback=document.createElement('span');fallback.textContent=(item.name||'?').slice(0,1).toLocaleUpperCase();avatar.append(image,fallback);const text=document.createElement('span');text.className='token-catalog-row-text';const name=document.createElement('strong');name.textContent=item.name||item.id;const detail=document.createElement('small');if(tokenCatalogKind==='presets')detail.textContent=item.kind||'Шаблон';else{const preset=characterCatalog.presets.find(value=>value.id===item.presetId);detail.textContent=preset?.name||'Сохранённый персонаж';}text.append(name,detail);row.append(avatar,text);row.onclick=()=>{tokenCatalogSelection=item.id;for(const option of list.children)option.setAttribute('aria-selected',String(option===row));$('tokenCatalogPlace').disabled=false;$('tokenCatalogEditPreset').disabled=false;};row.ondblclick=()=>placeTokenCatalogSelection();list.append(row);}
 const avatarFrames=list.querySelectorAll('.token-catalog-avatar[data-avatar-asset]:not([data-avatar-asset=""])');if(typeof IntersectionObserver==='undefined'){for(const frame of avatarFrames)loadTokenCatalogAvatar(frame.querySelector('img'),frame.dataset.avatarAsset);}else{tokenCatalogAvatarObserver=new IntersectionObserver(entries=>{for(const entry of entries){const frame=entry.target,image=frame.querySelector('img');if(entry.isIntersecting)loadTokenCatalogAvatar(image,frame.dataset.avatarAsset);else{image._avatarController?.abort();if(image.src.startsWith('blob:'))URL.revokeObjectURL(image.src);image.removeAttribute('src');image.hidden=true;image.nextElementSibling.hidden=false;}}},{root:list,rootMargin:'64px'});for(const frame of avatarFrames)tokenCatalogAvatarObserver.observe(frame);}
 $('tokenCatalogEmpty').hidden=items.length>0||characterCatalog.loading.has(tokenCatalogKind);
 const loading=characterCatalog.loading.has(tokenCatalogKind),more=characterCatalog.next[tokenCatalogKind];$('tokenCatalogMore').hidden=!more&&!loading;$('tokenCatalogMore').disabled=loading;$('tokenCatalogMore').textContent=loading?'Загрузка…':'Показать ещё';$('tokenCatalogEditPreset').hidden=tokenCatalogKind!=='presets';$('tokenCatalogEditPreset').disabled=!tokenCatalogSelection||!isEditorView();$('tokenCatalogPlace').disabled=!tokenCatalogSelection||!isEditorView();if(tokenCatalogAnchor)positionTokenCatalogPicker(tokenCatalogAnchor);
}
function positionTokenCatalogPicker(anchor){const picker=$('tokenCatalogPicker'),rect=anchor.getBoundingClientRect(),width=picker.offsetWidth,height=picker.offsetHeight;picker.style.left=`${Math.max(8,Math.min(rect.right+12,window.innerWidth-width-8))}px`;picker.style.top=`${Math.max(8,Math.min(rect.top,window.innerHeight-height-8))}px`;}
function openTokenCatalogPicker(kind,anchor){tokenCatalogKind=kind;tokenCatalogSelection='';tokenCatalogAnchor=anchor;$('tokenCatalogSearch').value='';$('tokenCatalogPicker').hidden=false;renderTokenCreateOptions();$('tokenCatalogSearch').focus();}
function closeTokenCatalogPicker(){clearTokenCatalogAvatars();$('tokenCatalogPicker').hidden=true;tokenCatalogSelection='';tokenCatalogAnchor=null;for(const choice of tokenCreateControls.querySelectorAll('[data-token-catalog]'))choice.setAttribute('aria-expanded','false');}
function placeTokenCatalogSelection(){if(!isEditorView()||!tokenCatalogSelection)return;const character=tokenCatalogKind==='presets'?{presetId:tokenCatalogSelection}:{characterId:tokenCatalogSelection};if(addToken(character))closeTokenCreatePanel();}
function closeTokenCreatePanel(){closeTokenCatalogPicker();tokenCreateControls.hidden=true;$('add').setAttribute('aria-expanded','false');}
$('add').onclick=()=>{
 if(!isEditorView())return;
 if(!tokenCreateControls.hidden){closeTokenCreatePanel();return;}
 renderTokenCreateOptions();tokenCreateControls.hidden=false;$('add').setAttribute('aria-expanded','true');
};
for(const button of tokenCreateControls.querySelectorAll('[data-token-catalog]'))button.onclick=()=>{for(const choice of tokenCreateControls.querySelectorAll('[data-token-catalog]'))choice.setAttribute('aria-expanded',String(choice===button));openTokenCatalogPicker(button.dataset.tokenCatalog,button);};
$('tokenCatalogRosterTab').onclick=()=>{tokenCatalogKind='roster';tokenCatalogSelection='';renderTokenCreateOptions();};
$('tokenCatalogPresetsTab').onclick=()=>{tokenCatalogKind='presets';tokenCatalogSelection='';renderTokenCreateOptions();};
$('tokenCatalogSearch').oninput=renderTokenCreateOptions;
$('tokenCatalogMore').onclick=()=>characterCatalog.more(tokenCatalogKind).catch(error=>toast(error.message));
$('tokenCatalogCancel').onclick=closeTokenCatalogPicker;
tokenCreateControls.prepend(popupClose(closeTokenCreatePanel));$('tokenCatalogPicker').prepend(popupClose(closeTokenCatalogPicker));
$('tokenCatalogPlace').onclick=placeTokenCatalogSelection;
$('tokenCatalogEditPreset').onclick=()=>{if(tokenCatalogKind==='presets'&&tokenCatalogSelection)openPresetSheet(tokenCatalogSelection);};
$('addTokenGroup').onclick=()=>{if(!isEditorView())return;closeTokenCreatePanel();npcManager.open();npcManager.showSpawn();};
$('addEmptyToken').onclick=()=>{if(isEditorView()&&addToken())closeTokenCreatePanel();};
$('addImageToken').onclick=async()=>{if(!isEditorView())return;closeTokenCreatePanel();const scene=objectContext();try{const result=await mediaLibrary.openPicker({title:'Изображение персонажа',variant:'avatar.png'});if(result?.asset&&scene===objectContext()&&isEditorView())addToken({avatarAssetId:result.asset.id});}catch(e){toast(e.message);}};
async function quickSceneUpload(files,event=null){
 if(!isEditorView()||!files.length)return;if(actionTargetPicker.request||transitionDraft||walkableTool||renderBoundsTool)throw Error('Сначала завершите текущую операцию на карте');
 const ctx={sceneId:state.scene.id,floorId:currentFloorID},p=event?point(event):{x:viewport.w/2,y:viewport.h/2},position={x:camera.x+p.x/camera.scale,y:camera.y+p.y/camera.scale};const controller=new AbortController();uploadControllers.add(controller);
 try{toast('Загрузка в медиатеку…');const result=await mediaLibrary.importRaw(files,'',controller.signal);mediaLibrary.changed(result.catalog?.revision);if(controller.signal.aborted||ctx.sceneId!==objectContext()||!isEditorView())return;
 if(!result.paths?.length)throw Error(result.issues?.[0]?.message||'Изображения не загружены');if(result.paths.length>256)throw Error('Изображения добавлены в медиатеку. Размещайте не более 256 за раз.');
 const placed=await mediaRequest('/place',{paths:result.paths,sceneId:ctx.sceneId,floorId:ctx.floorId,...position},controller.signal);
 toast(`Размещено: ${placed.count} · ${placed.layerName}${result.skipped?' · пропущено: '+result.skipped:''}`);
 }finally{uploadControllers.delete(controller);}
}
$('mapUpload').onchange=async e=>{const control=e.target,files=[...control.files];control.value='';control.disabled=true;try{await quickSceneUpload(files);}catch(e){if(e.name!=='AbortError')toast(e.message);}finally{control.disabled=false;}};
const externalFiles=e=>e.dataTransfer?.types?.includes('Files');
const mapDropAllowed=e=>isEditorView()&&!$('workspace').hidden&&!canvas.closest('[hidden]')&&!document.querySelector('dialog[open]')&&![...document.querySelectorAll('[role=dialog][aria-modal=true]')].some(el=>!el.closest('[hidden]')&&el.getClientRects().length)&&!e.target.closest?.('input,textarea,[contenteditable=true],#mediaLibraryMount');
window.addEventListener('paste',async e=>{if(e.defaultPrevented||!mapDropAllowed(e))return;const files=[...(e.clipboardData?.items||[])].filter(item=>item.kind==='file'&&item.type.startsWith('image/')).map(item=>item.getAsFile()).filter(Boolean);if(!files.length){if(e.target===canvas&&!bestiary.opened&&pasteAssets())e.preventDefault();return;}e.preventDefault();try{await quickSceneUpload(files);}catch(error){if(error.name!=='AbortError')toast(error.message);}});
window.addEventListener('dragover',e=>{if(!externalFiles(e)||e.defaultPrevented)return;e.preventDefault();e.dataTransfer.dropEffect=mapDropAllowed(e)?'copy':'none';});
window.addEventListener('drop',async e=>{if(!externalFiles(e)||e.defaultPrevented)return;e.preventDefault();if(!mapDropAllowed(e))return;const files=[...e.dataTransfer.files].filter(f=>/\.(png|jpe?g|webp|gif|bmp|avif|zip)$/i.test(f.name)||f.type.startsWith('image/'));if(!files.length){toast('Выберите поддерживаемое изображение');return;}const r=canvas.getBoundingClientRect(),onMap=e.clientX>=r.left&&e.clientX<=r.right&&e.clientY>=r.top&&e.clientY<=r.bottom;try{await quickSceneUpload(files,onMap?e:null);}catch(error){if(error.name!=='AbortError')toast(error.message);}});
function scheduleSceneResize(){sceneResizePending=true;}
function resize(){
 sceneResizePending=false;
 const {width,height}=$('stage').getBoundingClientRect();
 const next={w:Math.max(1,width),h:Math.max(1,height)};
 const dpr=Math.min(devicePixelRatio||1,2);
 next.pixelWidth=Math.round(next.w*dpr);
 next.pixelHeight=Math.round(next.h*dpr);
 // The right dock crops the stage. Only a resize of the whole workspace
 // should move the camera or change the reference point for saved views.
 const frame={w:Math.max(1,$('workspace').getBoundingClientRect().width),h:next.h};
 // On narrow screens the dock overlays the stage. Keep movement notices
 // inside the visible part without changing the map or the pointer ray.
 next.cardWidth=Math.min(next.w,frame.w-$('sceneDock').offsetWidth);
 if(next.w===viewport.w&&next.h===viewport.h&&frame.w===workspaceSize.w&&next.cardWidth===viewport.cardWidth&&
    next.pixelWidth===viewport.pixelWidth&&next.pixelHeight===viewport.pixelHeight)return;
 processMapPan();
 if(sceneCameraInitialized&&(frame.w!==workspaceSize.w||frame.h!==workspaceSize.h)){
  camera=cameraFromCenter(cameraCenter(camera,workspaceSize),frame);
  renderDiagnostics.count('camera_viewport_resize');
 }
 workspaceSize=frame;
 viewport=next;
 if(controlCursor&&(controlCursor.x>next.w||controlCursor.y>next.h))controlCursor=null;
 if(drag?.type==='pan'){drag.x=camera.x;drag.y=camera.y;drag.px=drag.clientX;drag.py=drag.clientY;}
 dirty=true;
}
// Dock mutations precede rAF. ResizeObserver alone reports the new layout
// after that frame's draw, leaving the previous map stretched for one paint.
new MutationObserver(scheduleSceneResize).observe($('sceneDock'),{attributes:true,attributeFilter:['hidden','style']});
const sceneResizeObserver=new ResizeObserver(scheduleSceneResize);
sceneResizeObserver.observe($('stage'));
sceneResizeObserver.observe($('workspace'));
function fit(){pauseRpgCamera();transitionFollow=null;const bounds=floorCameraBounds(state,currentFloorID),entry=state?.entry;if(bounds){camera.scale=Math.max(.015,Math.min(2,(viewport.w-70)/bounds.width,(viewport.h-70)/bounds.height));camera.x=(bounds.left+bounds.right)/2-viewport.w/2/camera.scale;camera.y=(bounds.top+bounds.bottom)/2-viewport.h/2/camera.scale;}else{const scale=.75,cx=entry?.x??0,cy=entry?.y??0;camera={x:cx-viewport.w/(2*scale),y:cy-viewport.h/(2*scale),scale};}scheduleViewportSave();mapTools.updateWizardStatus();dirty=true;}
function zoom(factor,x=viewport.w/2,y=viewport.h/2){transitionFollow=null;processMapPan();renderDiagnostics.count('camera_zoom_input');objectPointer=null;hideAreaInspection();objectPresentation.pointer(null,0,0,false);const wx=camera.x+x/camera.scale,wy=camera.y+y/camera.scale;camera.scale=Math.max(.015,Math.min(4,camera.scale*factor));camera.x=wx-x/camera.scale;camera.y=wy-y/camera.scale;if(drag?.type==='pan'){drag.x=camera.x;drag.y=camera.y;drag.px=drag.clientX;drag.py=drag.clientY;}scheduleViewportSave();mapTools.updateWizardStatus();dirty=true;}
$('fit').onclick=fit;$('plus').onclick=()=>zoom(1.25);$('minus').onclick=()=>zoom(.8);$('grid').onclick=()=>{if(mapTools.toggleGridPreview())return;const presentation=mapTools.gridPresentation(grid);grid={key:presentation.key,visible:!presentation.visible};dirty=true;};
const point=e=>{const r=canvas.getBoundingClientRect();return{x:e.clientX-r.left,y:e.clientY-r.top};};
let spacePressed=false;
function releaseSpace(){
 if(!spacePressed)return;
 spacePressed=false;
 canvas.classList.remove('is-space-panning');
}
function captureMapPointer(e){
 canvas.focus();
 try{canvas.setPointerCapture(e.pointerId);}catch{}
}
function startMapPan(e,onClick){
 flushIdleAim();controlCursor=null;
 e.preventDefault();
 drag={type:'pan',pointerId:e.pointerId,buttonMask:e.button===1?4:1,px:e.clientX,py:e.clientY,x:camera.x,y:camera.y,clientX:e.clientX,clientY:e.clientY,onClick};
 canvas.classList.add('is-panning');
 objectPointer=null;objectPresentation.pointer(null,0,0,false);
 targetHover=null;dirty=true;
}
function processMapPan(){
 if(drag?.type!=='pan'||!drag.pointerDirty)return;
 drag.pointerDirty=false;
 const x=drag.x-(drag.clientX-drag.px)/camera.scale,y=drag.y-(drag.clientY-drag.py)/camera.scale;
 if(x===camera.x&&y===camera.y)return;
 pauseRpgCamera();
 camera.x=x;camera.y=y;scheduleViewportSave();dirty=true;
}
function endMapPan(){
 processMapPan();const pointerId=drag.pointerId;
 drag=null;
 canvas.classList.remove('is-panning');
 if(canvas.hasPointerCapture(pointerId))canvas.releasePointerCapture(pointerId);
}
function resetMapPan(){
 releaseSpace();
 mapFrame=framedTokens=toolPointer=null;
 if(drag?.type==='tokenGroup'||drag?.type==='transitionPlace'){drag=null;dirty=true;}
 if(drag?.type==='pan')endMapPan();
}
function handleMapToolShortcut(e){
 if(e.code!=='Space'&&e.code!=='KeyH'&&e.code!=='KeyV')return false;
 if(e.defaultPrevented||e.isComposing||e.ctrlKey||e.metaKey||e.altKey||e.shiftKey)return false;
 if(!state||previewSwitchPending||!workspaceActive()||textControl(e.target)||document.querySelector('dialog[open]'))return false;
 if(e.code==='Space'&&e.target.closest?.('input,summary,a,button:not(.scene-tab),[role=button]')&&!canvas.matches(':hover'))return false;
 e.preventDefault();
 if(e.repeat)return true;
 if(e.code==='Space'){
  spacePressed=true;
  canvas.classList.add('is-space-panning');
 }else mapTools.activate(e.code==='KeyV'&&mapTools.hand?'cursor':'hand');
 objectPointer=null;hideAreaInspection();objectPresentation.pointer(null,0,0,false);
 dirty=true;
 return true;
}
document.addEventListener('keydown',e=>{if(handleMapToolShortcut(e))e.stopImmediatePropagation();},true);
canvas.addEventListener('blur',releaseSpace);
function stopKeyboardInput(){if(transitionFollow?.resume)transitionFollow.resume.released=true;moveKeys.clear();controlCursor=null;if(drag?.input==='keys'&&!drag.combat)endDrag(true);flushIdleAim();dirty=true;}
canvas.addEventListener('blur',stopKeyboardInput);
window.addEventListener('blur',stopKeyboardInput);
document.addEventListener('visibilitychange',()=>{if(document.hidden){stopKeyboardInput();stopEmoteSound();}});
window.addEventListener('keyup',e=>{
 if(!moveKeys.has(e.code))return;
 // A complete tap can fall between animation frames.
 if(drag?.input==='keys'&&workspaceActive())tickTokenControls(performance.now(),true);
 moveKeys.delete(e.code);
 if(!moveKeys.size&&drag?.input==='keys'&&!drag.combat)endDrag(true);
 dirty=true;
},true);
window.addEventListener('keyup',e=>{if(e.code==='Space')releaseSpace();},true);
function hiddenByVision(x,y){
 return state?.vision?.hideOutsideVision&&!visionContains(state.vision,currentFloorID,x,y);
}
function targetedObjectAt(x,y){
 if(!state||hiddenByVision(x,y))return null;
 // Respect visual stacking; transparent pixels do not block the object below.
 const floors=compositeFloors(state,currentFloorID).filter(f=>f.alpha>0).reverse();
 for(const {floor} of floors){if(!pointInRenderBounds(state,floor.id,x,y))continue;for(const element of elementsAtPoint(state,floor.id,x,y,sceneRenderIndex,true)){if(!isSceneObject(element))continue;const hit=objectMasks.hit(element,state.assets?.[element.assetId],x,y);if(hit===true)return element;if(hit===null)return {loading:true,id:element.id};}}
 return null;
}
let objectPointer=null;
const areaInspectTip=document.createElement('div');areaInspectTip.className='character-stat-inspection area-inspection';areaInspectTip.hidden=true;document.body.append(areaInspectTip);
let inspectedAreas=[],inspectedAreaGM=false;
function hideAreaInspection(){areaInspectTip.hidden=true;inspectedAreas=[];}
function showAreaInspection(areas,cx,cy,gm){
 if(inspectedAreaGM!==gm||inspectedAreas.length!==areas.length||areas.some((a,i)=>a!==inspectedAreas[i])){
  inspectedAreas=areas;inspectedAreaGM=gm;areaInspectTip.replaceChildren();
  for(const a of areas.slice(0,3)){const section=document.createElement('section'),title=document.createElement('strong');title.textContent=gm?(a.inspection?.name||a.effectId||'Область воздействия'):'Область воздействия';section.append(title);for(const line of areaInspectionLines(a,gm)){const p=document.createElement('p');p.textContent=line;section.append(p);}areaInspectTip.append(section);}
  if(areas.length>3){const p=document.createElement('small');p.textContent=`Ещё областей: ${areas.length-3}`;areaInspectTip.append(p);}
 }
 areaInspectTip.hidden=false;areaInspectTip.style.left=`${Math.max(8,Math.min(cx+16,innerWidth-areaInspectTip.offsetWidth-8))}px`;areaInspectTip.style.top=`${Math.max(8,Math.min(cy+16,innerHeight-areaInspectTip.offsetHeight-8))}px`;
}
function characterHoverTokenAt(x,y){return targetedTokenAt(x,y);}
function tokenEffectHoverAt(x,y){
 if(!state||drag||spacePressed||mapTools.hand||actionTargetPicker.request||tokenEffectMode==='off')return null;
 const id=tokenEffectBadgeAt(tokenEffectBadges,(x-camera.x)*camera.scale,(y-camera.y)*camera.scale);
 const token=state.tokens?.[id];
 if(!token||!showsTokenEffects(state.characterDisplays?.[token.characterInstanceId],tokenEffectMode)||hiddenByVision(x,y))return null;
 return {id:`effects:${id}:${tokenEffectMode}`,characterTokenId:id,characterId:token.characterInstanceId,tokenEffects:tokenEffectMode};
}
function updatePresentationPointer(x,y,cx,cy,alt,effect=alt?tokenEffectHoverAt(x,y):null){
 if(effect){hideAreaInspection();objectPresentation.pointer(effect,cx,cy,true);return;}
 const token=alt?characterHoverTokenAt(x,y):null;
 const gm=isEditorView(),hits=alt&&!token&&!drag&&!actionTargetPicker.request&&!mapTools.mode&&state&&
  (gm?!hiddenByVision(x,y):pointInRenderBounds(state,currentFloorID,x,y)&&visionContains(state.vision,currentFloorID,x,y))?
  areasAtPoint(state,currentFloorID,x,y,gm,visuals):[];
 if(hits.length){objectPresentation.pointer(null,cx,cy,alt);showAreaInspection(hits,cx,cy,gm);return;}hideAreaInspection();
 const element=token?{id:`character:${token.id}`,characterTokenId:token.id}:targetedObjectAt(x,y);
 objectPresentation.pointer(element?.loading?null:element,cx,cy,alt);
}
function updateObjectPointer(e,x,y){objectPointer={x:e.clientX,y:e.clientY};updatePresentationPointer(x,y,e.clientX,e.clientY,e.altKey);}
function refreshPresentationPointer(alt){if(!state||!objectPointer||drag){hideAreaInspection();objectPresentation.setAlt(alt);return;}const rect=canvas.getBoundingClientRect();updatePresentationPointer(camera.x+(objectPointer.x-rect.left)/camera.scale,camera.y+(objectPointer.y-rect.top)/camera.scale,objectPointer.x,objectPointer.y,alt);}
canvas.addEventListener('pointerleave',()=>{objectPointer=null;hideAreaInspection();objectPresentation.pointer(null,0,0,objectPresentation.alt);});
window.addEventListener('keydown',e=>{if(e.key==='Alt'&&!e.repeat&&!document.querySelector('dialog[open]'))refreshPresentationPointer(true);});
window.addEventListener('keyup',e=>{if(e.key==='Alt')refreshPresentationPointer(false);});
window.addEventListener('blur',()=>{resetMapPan();objectPointer=null;hideAreaInspection();objectPresentation.setAlt(false);objectPresentation.pointer(null,0,0,false);});
// The spatial index contains authority positions. Add displaced tokens even
// when their authoritative bounds no longer intersect the pointer or view.
function visualCandidates(left,top,right,bottom){
 const candidates=new Map(tokenIndex.query(left,top,right,bottom).map(t=>[t.id,t]));
 function include(id){const token=state?.tokens?.[id];if(token)candidates.set(id,token);}
 for(const id of movingTokens)include(id);
 for(const [id,r] of npcPlayback.plans)if(r.plan.active)include(id);
 if(drag?.type==='token')include(drag.id);
 for(const c of positionOutbox?.data.queue||[])if(c.type==='final')include(c.token.id);
 if(maneuverSight.active)for(const id of candidates.keys())if(maneuverSight.hides(id))candidates.delete(id);
 return [...candidates.values()];
}
function displayedToken(t){
 if(!t)return null;
 const v=visuals.get(t.id)||t;
 return {...t,x:v.x,y:v.y};
}
function visualHit(t,x,y){
 const v=visuals.get(t.id)||t;
 return (x-v.x)**2+(y-v.y)**2<=(t.size/2)**2;
}
function targetedTokenAt(x,y,picking=false){
 if(!state)return null;
 const pad=picking?12/camera.scale:0;
 const candidates=visualCandidates(x-pad,y-pad,x+pad,y+pad).reverse(),gm=isEditorView();
 if(!candidates.length||hiddenByVision(x,y))return null;
 for(const {floor,alpha} of compositeFloors(state,currentFloorID).reverse()){
  if(alpha<=0||!gm&&!pointInRenderBounds(state,floor.id,x,y))continue;
  const layers=orderedLayers(state,floor.id).reverse(),hits=elementsAtPoint(state,floor.id,x,y,sceneRenderIndex);
  for(const layer of layers){
   if(layer.kind==='tokens'){
    if(picking&&gm){
     let nearest=null,distance=Infinity;
     for(const t of candidates){
      if(t.floorId!==floor.id||(t.opacity??1)<=0)continue;
      const pose=visuals.get(t.id)||t,d=Math.hypot(pose.x-x,pose.y-y);
      if(d<distance&&d<=Math.max(pad,t.size/2)){nearest=t;distance=d;}
     }
     if(nearest)return nearest;
     continue;
    }
    const token=candidates.find(t=>t.floorId===floor.id&&t.characterInstanceId&&(gm||!t.hidden)&&(t.opacity??1)>0&&visualHit(t,x,y)&&(gm||guidePointVisible(visuals.get(t.id)||t)));
    if(token)return token;
   }else if(layer.visible&&layer.opacity>0){
    for(const element of hits){if(element.layerId!==layer.id||alpha*layer.opacity*element.opacity<1)continue;const pixel=elementAlphaAt(element,x,y);if(pixel===null||pixel===255)return null;}
   }
  }
 }
 return null;
}
// Keep only the opening poses of admitted tokens. Movement and sheet updates
// never trigger network traffic or a walk over the scene.
function targetRecheck(sceneId,action){
 // A previous action's animation can present an already received update
 // after the new list arrives. Compare receipt order, not presentation time.
 const sheetRevision=()=>characterWatch.queue.at(-1)?.message.revision??characterWatch.revision;
 const revision=state.revision,sheet=sheetRevision(),obstacles=state.obstacles?.version;
 const updates=new WeakSet();
 // Ignore interpolation toward an already confirmed position. Only NPC
 // routes advance autonomously between messages.
 const pose=id=>npcPlayback.plans.get(id)?.pose||state.tokens[id];
 const capture=(id,characterId)=>{
  const p=pose(id);
  return {characterId,x:p?.x,y:p?.y};
 };
 const changed=(id,saved)=>{
  const characterId=state.tokens[id]?.characterInstanceId;
  if(updates.has(displayUpdateSeq.get(characterId)))return true;
  if(!saved)return state.revision!==revision||!!npcPlayback.plans.get(id)?.plan.active;
  const p=pose(id);
  return characterId!==saved.characterId||p?.x!==saved.x||p?.y!==saved.y;
 };
 const actor=capture(action.actorTokenId,action.characterId);
 return {
  capture,updates,
  changed(id,saved){
   return this.areasChanged||sheetRevision()!==sheet||obstacles!==state.obstacles?.version||
    changed(action.actorTokenId,actor)||changed(id,saved);
  },
  send(tokenId){
   const seq=++nextActionAdmission;
   return send({type:'actionTargets',sceneId,seq,action,tokenId})&&seq;
  }
 };
}
function actionGuideSource(){
 const request=actionTargetPicker.request,action=request?.action;
 if(!action)return null;
 if(request.movement?.center)return request.movement.center;
 const placement=request.movement?.kind==='place'&&actionTargetPicker.selector==='select(point)';
 const token=placement&&action.targetTokenId?state.tokens?.[action.targetTokenId]:navigationToken(action.actorTokenId);
 return displayedToken(token||(!actionTargetPicker.spatial?Object.values(state?.tokens||{}).find(t=>t.floorId===currentFloorID&&t.characterInstanceId===action.characterId&&canMove(t)):null));
}
function actionGuideTarget(hover){if(hover?.door){const d=hover.door;return{x:(d.a.x+d.b.x)/2,y:(d.a.y+d.b.y)/2,floorId:d.floorId};}if(hover?.object?.transform){const t=hover.object.transform;return{x:t.x+t.width/2,y:t.y+t.height/2,floorId:hover.object.floorId};}return hover?.token?displayedToken(state.tokens[hover.token.id]):hover;}
function occupiedMovementPoint(token,point){
 const radius=token.size/2;
 return tokenIndex.query(point.x-radius,point.y-radius,point.x+radius,point.y+radius)
  .some(t=>t.id!==token.id&&t.floorId===currentFloorID&&Math.hypot(t.x-point.x,t.y-point.y)<radius+t.size/2-1e-8);
}
function actionGuideStatus(hover){
 const source=actionGuideSource(),target=actionGuideTarget(hover),settings=settingsOf(state);
 const request=actionTargetPicker.request,rule=request?.movement;
 const pointMovement=actionTargetPicker.selector==='select(point)'&&rule;
 const uncertain=hover?.token&&actionTargetPicker.admissionChanged(hover.token.id);
 const verified=hover?.token&&!uncertain&&request.rangeChecked&&actionTargetPicker.acceptsTarget(target?.characterInstanceId,target?.id);
 const status=spatialTargetStatus(source,target,settings,verified?null:actionTargetPicker.rangeMeters,!!pointMovement);
 if(actionTargetPicker.spatial&&(!source||source.floorId!==currentFloorID||target?.floorId&&target.floorId!==currentFloorID))status.allowed=false;
 if(directionalArea(actionTargetPicker.areaForm)){
  if(status.meters===0)return {...status,allowed:false,meters:null,label:'Укажите направление в стороне от токена',hits:[]};
  return {...status,hits:[]};
 }
 if(rule&&!status.allowed&&status.meters!==null)status.label='Цель вне дальности';
 if(pointMovement){
  if(!status.allowed)return {...status,label:source?'Точка вне дальности':'Цель недоступна',hits:[]};
  if(rule.area){
   const allowed=status.meters>=.001&&canMoveTokenSegment(state,currentFloorID,rule.kind==='place'?target:source,target,{});
   return {...status,allowed,label:allowed?status.label:'Выберите доступную точку',movementFrom:source,movementTo:target,hits:[]};
  }
  if(rule.kind==='walk')return actionMovementForecast(source,target,status,rule.kind);
  const occupied=occupiedMovementPoint(source,target);
  const allowed=status.meters>=.001&&!occupied&&canMoveTokenSegment(state,currentFloorID,target,target,{});
  return {...status,allowed,label:occupied?'Место занято':allowed?status.label:'Выберите доступную точку',hits:[]};
 }
 const trace=actionTargetPicker.spatial&&source&&target?traceActionGuide(state,currentFloorID,source,target,actionTargetPicker.policy,hover?.door?.id):{hits:[]};
 if(trace.blocked){status.allowed=false;status.label='Траектория заблокирована';}
 else if(trace.modified){status.label+=' · Модификатор';}
 if(status.allowed&&!uncertain&&hover?.token&&(rule?.kind==='push'||rule?.kind==='pull')){
  const dx=target.x-source.x,dy=target.y-source.y,gap=Math.hypot(dx,dy),factor=settings.calibration?.metersPerUnit;
  if(gap>0&&factor>0){
   const reach=rule.distance_m/factor;
   const distance=rule.kind==='push'?reach:-Math.min(reach,Math.max(0,gap-(source.size+target.size)/2));
   return actionMovementForecast(target,{x:target.x+distance*dx/gap,y:target.y+distance*dy/gap},status,rule.kind);
  }
 }
 return {...status,...trace,uncertain};
}
function actionMovementForecast(from,to,status,kind){
 const passage=kind==='walk'&&hasMovementPassage(state,from);
 const {point,clipped}=straightTokenMovement(state,currentFloorID,from,to,{ignoreObstacles:passage});
 // A forced target can have private push/pull grants. A local wall hit
 // cannot establish its actual endpoint or veto the server's admission.
 const verifyPassage=passage?tokenPathHitsObstacle(state,currentFloorID,from,point):
  kind!=='walk'&&clipped&&tokenPathHitsObstacle(state,currentFloorID,from,to);
 const length=spatialTargetStatus(from,point,settingsOf(state)).meters;
 const occupied=occupiedMovementPoint(from,point);
 return {...status,allowed:verifyPassage||length>=.001&&!occupied,verifyPassage,label:occupied?'Место занято':length<.001?'Нет доступного отрезка':status.label,
  movementFrom:from,movementTo:point,modified:clipped,hits:[]};
}
let movementNotice=null,movementNoticeTimer;
function showMovementNotice(token,text,target=cursorWorld()){
 if(!token||!text||token.floorId!==currentFloorID)return;
 movementNotice={scene:state.scene.id,floor:token.floorId,id:token.id,target,text};
 clearTimeout(movementNoticeTimer);
 movementNoticeTimer=setTimeout(()=>{movementNotice=null;dirty=true;},1700);
 dirty=true;
}
function guideScreen(p){return {x:(p.x-camera.x)*camera.scale,y:(p.y-camera.y)*camera.scale};}
const guideAreaLabels=[];
function guideTokenBounds(){
 const result=guideAreaLabels.slice(),c=camera.scale;
 for(const {left,top,right,bottom} of tokenEffectBadges)result.push({x:left-3,y:top-3,w:right-left+6,h:bottom-top+6});
 if(actionTargetPicker.request)result.push({x:viewport.w/2-224,y:10,w:448,h:80});
 for(const t of visualCandidates(camera.x,camera.y,camera.x+viewport.w/c,camera.y+viewport.h/c)){
  if(t.floorId!==currentFloorID||!t.opacity&&t.opacity!==undefined)continue;
  const p=guideScreen(displayedToken(t)),r=t.size*c/2+4;
  result.push({x:p.x-r-5,y:p.y-r,w:r*2+10,h:r*2+24});
 }
 return result;
}
function guidePointVisible(p){
 return isEditorView()||pointInRenderBounds(state,currentFloorID,p.x,p.y)&&(!state.vision||visionContains(state.vision,currentFloorID,p.x,p.y));
}
function drawPreparedZones(){
 const factor=settingsOf(state).calibration?.metersPerUnit;
 if(!(factor>0))return;
 const pending=actionTargetPicker.request?.preparation;
 const rows=state?.initiative?.preparations||[];
 if(!pending&&!rows.length)return;
 ctx.save();ctx.strokeStyle='#e7b76b';ctx.fillStyle='rgba(231,183,107,0.07)';ctx.lineWidth=1.5/camera.scale;ctx.setLineDash([6/camera.scale,4/camera.scale]);
 const draw=p=>{
  if(p.floorId!==currentFloorID||p.trigger==='defend'||!(p.radius>0))return;
  const h=p.heading*Math.PI/180,half=p.angle*Math.PI/360;
  ctx.beginPath();if(p.angle<360)ctx.moveTo(p.x,p.y);ctx.arc(p.x,p.y,p.radius/factor,h-half,h+half);ctx.closePath();ctx.fill();ctx.stroke();
 };
 for(const p of rows)draw(p);
 if(pending&&pending.turnId===state?.initiative?.turnId){
  const hover=targetHover?{x:targetHover.x,y:targetHover.y,floorId:currentFloorID}:null;
  const radius=selectedPreparationRadius(pending,hover);
  ctx.strokeStyle='#f0d091';ctx.fillStyle='rgba(231,183,107,0.16)';ctx.setLineDash([]);
  draw({...pending.origin,angle:pending.angle,radius});
 }
 ctx.restore();
}
function drawSpatialGuide(previewConeDrawn){
 const g=drag,status=g?.movementStatus;
 const options={width:viewport.w,height:viewport.h,cardWidth:viewport.cardWidth,tokens:guideTokenBounds};
 if(!isEditorView())options.visible=p=>guidePointVisible({x:camera.x+p.x/camera.scale,y:camera.y+p.y/camera.scale});
 if(g?.combat&&(g.moved||g.blockedPreview)&&status&&state?.tokens?.[g.id]&&g.floorId===currentFloorID){
  const from=g.combat.from,a=guideScreen(from),b=guideScreen(g),token=state.tokens[g.id],r=Math.max(8,token.size*camera.scale/2);
  const verifyPassage=hasMovementPassage(state,token);
  const hits=traceMovementGuide(state,g.floorId,from,g,{ignoreObstacles:g.ignoreObstacles,verifyPassage,areaEntries:status.areaEntries}).hits;
  const exit=g.crossingPreview?.result?.exit;
  if(exit&&status.allowed&&g.crossingPreview.key===movementPreviewKey(g)){
   const source=state.tokens[exit.tokenId];
   if(source?.floorId===currentFloorID){
    const t=exit.fraction,point={x:a.x+t*(b.x-a.x),y:a.y+t*(b.y-a.y)};
    if(!options.visible||options.visible(point)){
     options.exit={point,center:guideScreen(source)};
     hits.push({t,name:'Выход из зоны',effects:[{primaryTag:'action.melee',text:exit.melee?'Возможен удар':'Возможен ответ'}]});
     hits.sort((x,y)=>x.t-y.t);
    }
   }
  }
  let contact=null;
  const collision=g.blockedPreview;
  if(collision&&guidePointVisible(collision.point)){
   // The constrained endpoint may slide along the wall. Only the original
   // pointer ray gives the direction and point of the blocking contact.
   const sources=collision.walls?traceMovementGuide(state,g.floorId,from,collision.target,{wallsOnly:true}).hits.filter(h=>h.blocked&&Math.abs(h.t-collision.t)<1e-8):[];
   contact={point:guideScreen(collision.point),target:guideScreen(collision.target),sources};
  }
  const angle=lookAngleForToken(token);
  if(!previewConeDrawn&&Number.isFinite(angle)&&angle>0&&angle<360){
   const radius=Math.max(48,r+58),h=g.angle*Math.PI/180,half=angle*Math.PI/360;
   const edge=theta=>`${b.x+Math.cos(theta)*radius} ${b.y+Math.sin(theta)*radius}`;
   options.cone=`M${b.x} ${b.y}L${edge(h-half)}A${radius} ${radius} 0 ${angle>180?1:0} 1 ${edge(h+half)}Z`;
  }
  options.startRadius=r;options.radius=r;options.color=status.reason==='Расчёт пространственных эффектов'?paint.warning:status.reason?paint.bad:paint.ok;
  if(status.reason==='Расчёт пространственных эффектов'&&verifyPassage){
   options.notice={name:'Перемещение',text:'Проверяем проход и расход',uncertain:true};
  }else if(status.reason&&status.reason!=='Расчёт пространственных эффектов'&&!(contact?.sources.length&&status.reason==='Путь перекрыт')){
   options.notice={name:'Перемещение',text:status.reason};
  }else if(contact&&!contact.sources.length)options.notice={name:'Перемещение',text:'Путь перекрыт'};
  spatialGuide.draw(guideModel(a,b,hits,contact,options),options);return;
 }
 const pause=state?.initiative?.maneuver,actor=state?.tokens?.[pause?.tokenId];
 if(pause?.route&&actor?.floorId===currentFloorID){
  const a=guideScreen(pause.route.from),b=guideScreen(pause.route.to),at=guideScreen(actor);
  options.radius=actor.size*camera.scale/2;options.color=paint.ok;options.paused=true;
  const model=guideModel(a,b,[],null,options);model.first=at;
  spatialGuide.draw(model,options);return;
 }
 if(movementNotice&&state?.scene?.id===movementNotice.scene&&movementNotice.floor===currentFloorID){
  const token=state.tokens?.[movementNotice.id];
  if(token){
   const pose=visuals.get(token.id)||token,a=guideScreen(pose),target=movementNotice.target;
   const radius=token.size*camera.scale/2,min=radius+30;
   let b=target?guideScreen(target):a;
   if(Math.hypot(b.x-a.x,b.y-a.y)<min){
    const heading=target&&(target.x!==pose.x||target.y!==pose.y)?Math.atan2(target.y-pose.y,target.x-pose.x):((pose.heading??token.lookAngle)||0)*Math.PI/180;
    b={x:a.x+Math.cos(heading)*min,y:a.y+Math.sin(heading)*min};
   }
   options.startRadius=radius;options.color=paint.bad;
   options.notice={name:'Перемещение',text:movementNotice.text};
   spatialGuide.draw(guideModel(a,b,[],null,options),options);return;
  }
 }
 if(state&&actionTargetPicker.request&&!actionTargetPicker.request.preparation&&targetHover){
  const source=actionGuideSource(),target=actionGuideTarget(targetHover);
  if(source&&target&&source.floorId===currentFloorID&&(!target.floorId||target.floorId===currentFloorID)){
   const aim=actionGuideStatus(targetHover);
   if(aim.uncertain&&!aim.blocked){
    options.notice={name:'Прицеливание',text:'Проверим цель при выборе',uncertain:true};
   }else if(targetHover.object&&aim.allowed&&actionTargetPicker.request.allowed&&!actionTargetPicker.acceptsTarget(targetHover.object.id)){
    aim.allowed=false;aim.label='Действие недоступно для этого объекта';aim.meters=null;
   }else if(targetHover.token&&!actionTargetPicker.acceptsTarget(target.characterInstanceId,target.id)){
    aim.allowed=false;aim.label='Цель недоступна';aim.meters=null;
   }else if(aim.verifyPassage){
    options.notice={name:'Перемещение',text:'Проход определит сервер',uncertain:true};
   }
   options.aim=true;options.startRadius=source.size*camera.scale/2;
   options.color=options.notice?paint.warning:!aim.allowed?paint.bad:aim.modified?paint.warning:paint.ok;
   if(!aim.allowed&&!aim.blocked&&!aim.uncertain)options.notice={name:'Прицеливание',text:aim.meters===null||actionTargetPicker.request.movement?aim.label:'Цель вне дальности'};
   if(targetHover.token)options.radius=target.size*camera.scale/2+7;
   const factor=settingsOf(state).calibration?.metersPerUnit;
   if(actionTargetPicker.radiusMeters&&factor>0){
    const area=aimedArea(actionTargetPicker.areaForm,source,target);
    if(area){
     area.radiusMeters=actionTargetPicker.radiusMeters;area.color=aim.allowed?actionTargetPicker.areaColor:options.color;area.visible=true;
     if(isEditorView()&&state.obstacles?.floorId===currentFloorID)area.contour=areaAimContour(area,factor,state.obstacles.geometry,state.obstaclePresets);
     drawAreaShape(ctx,area,area.radiusMeters/factor,camera.scale,1,factor);
     if(aim.allowed&&directionalArea(area)){spatialGuide.hide();return;}
    }
   }
   spatialGuide.draw(guideModel(guideScreen(aim.movementFrom||source),guideScreen(aim.movementTo||target),aim.hits,null,options),options);return;
  }
 }
 spatialGuide.hide();
}
const alphaCanvas=typeof OffscreenCanvas!=='undefined'?new OffscreenCanvas(1,1):document.createElement('canvas');alphaCanvas.width=1;alphaCanvas.height=1;const alphaCtx=alphaCanvas.getContext('2d',{willReadFrequently:true});
function sampleBitmapAlpha(bitmap,x,y){if(!bitmap||x<0||y<0||x>=bitmap.width||y>=bitmap.height)return 0;try{alphaCtx.clearRect(0,0,1,1);alphaCtx.drawImage(bitmap,Math.max(0,Math.min(bitmap.width-1,x)),Math.max(0,Math.min(bitmap.height-1,y)),1,1,0,0,1,1);return alphaCtx.getImageData(0,0,1,1).data[3];}catch{return null;}}
function elementAlphaAt(element,x,y){if(!element.assetId&&element.interaction)return 255;const asset=state?.assets?.[element.assetId];if(!asset)return null;const local=inversePoint(element.transform,x,y),u=local.x/element.transform.width*asset.width,v=local.y/element.transform.height*asset.height;if(u<0||v<0||u>=asset.width||v>=asset.height)return 0;if(asset.renderMode==='tiled'){for(let z=0;z<asset.levels;z++){const unit=512*2**z,tx=Math.floor(u/unit),ty=Math.floor(v/unit),entry=memory.get(cacheKey(`${asset.id}/${z}_${tx}_${ty}.png`));if(!entry)continue;const spanX=Math.min(unit,asset.width-tx*unit),spanY=Math.min(unit,asset.height-ty*unit),px=(u-tx*unit)/spanX*entry.bitmap.width,py=(v-ty*unit)/spanY*entry.bitmap.height;return sampleBitmapAlpha(entry.bitmap,px,py);}return null;}const entry=memory.get(cacheKey(`${asset.id}/image.png`));if(!entry)return null;return sampleBitmapAlpha(entry.bitmap,u/asset.width*entry.bitmap.width,v/asset.height*entry.bitmap.height);}
const TRANSITION_DEFAULT_RADIUS=48;
function beginTransitionPlacement(e,x,y){
 const endpoint=transitionShape({floorId:currentFloorID,position:{x,y},radius:TRANSITION_DEFAULT_RADIUS},transitionDraft.shape);
 drag={type:'transitionPlace',pointerId:e.pointerId,startEndpoint:endpoint,preview:endpoint,moved:false};
 dirty=true;
}
function updateTransitionPlacement(e){
 const start=drag.startEndpoint,origin=start.position,at=npcMapPoint(e);
 transitionCursor=at;
 if(!drag.moved&&Math.hypot(at.x-origin.x,at.y-origin.y)*camera.scale<3)return;
 drag.moved=true;
 drag.preview=transformTransitionEndpoint(start,start.shape==='rect'?'diagonal':'radius',origin,at);
 dirty=true;
}
function finishTransitionPlacement(e){
 if(e.pointerId!==drag.pointerId)return;
 updateTransitionPlacement(e);
 const endpoint=drag.preview;
 drag=null;dirty=true;
 if(!transitionDraft||!isEditorView()||endpoint.floorId!==currentFloorID)return;
 if(transitionDraft.phase==='placingA'){
  transitionDraft={...transitionDraft,endpointA:endpoint,phase:'placingB'};
  toast('Поставьте точку B перехода');
 }else if(transitionDraft.phase==='placingB'){
  const transition={name:'',endpointA:cloneTransitionEndpoint(transitionDraft.endpointA),endpointB:cloneTransitionEndpoint(endpoint),direction:'bidirectional',showToPlayers:false,showName:false};
  if(queueCommand('transitionCreate',{transition}))transitionDraft={...transitionDraft,endpointB:endpoint,phase:'awaitingCreate',priorIds:Object.keys(state?.transitions||{})};
 }
 fillTransitionProperties();
}
canvas.onwheel=e=>{
 e.preventDefault();
 if(drag?.commitWhenPreview)return;
 if(e.ctrlKey&&e.deltaY&&(npcManager.resizeBrush(e)||mapTools.resizeBrush(e)||obstacleEditor.resizeBrush(e)||areaEditor.resizeBrush(e)))return;
 const heading=drag?.combat&&canTurnLook(state?.tokens?.[drag.id])&&!planPan?combatWheelHeading(drag.input,followLook,drag.angle,e.deltaY):null;
 if(heading!==null){if(heading!==drag.angle){drag.angle=heading;drag.pointerDirty=true;dirty=true;}return;}
 if(e.altKey&&objectPresentation.scrollHover(e.deltaY))return;
 const p=point(e);zoom(Math.exp(-e.deltaY*.001),p.x,p.y);
};
function lookTokenPose(token){const v=token&&visuals.get(token.id);return v?{...token,x:v.x,y:v.y}:token;}
function controlPreferenceKey(name){return `atlas-control/${credentials?.session||''}/${campaignStorageID()}/${name}`;}
function loadControlPreferences(){
 followLook=true;followCamera=false;
 for(const option of rpgOptions)rpgSettings[option.key]=option.initial;
 try{
  followLook=localStorage.getItem(controlPreferenceKey('look'))!=='0';
  followCamera=localStorage.getItem(controlPreferenceKey('camera'))==='1';
  for(const {key,max,step=1} of rpgOptions){
   const raw=localStorage.getItem(controlPreferenceKey(key)),value=Number(raw);
   if(raw?.trim()&&value>=0&&value<=max&&value%step===0)rpgSettings[key]=value;
  }
 }catch{}
}
function saveControlPreference(name,value){
 try{localStorage.setItem(controlPreferenceKey(name),String(Number(value)));return true;}catch{return false;}
}
function controlContext(token){return token?`${state.scene.id}/${currentFloorID}/${state.previewRevision||0}/${state.initiative?.realtimeMoveEpoch||0}/${isEditorView()?'gm':'player'}/${token.id}`:'';}
function controlledToken(){const t=state?.tokens?.[selected||state.activeTokenId];return t&&t.floorId===currentFloorID&&canMove(t)&&!pendingActiveSwitch?t:null;}
function tokenInputAvailable(){
 if(!state||transitionFollow||!workspaceActive()||previewSwitchPending||pendingActiveSwitch)return false;
 if(mediaLibrary.dragPaths.length||sceneTree.drag?.kind==='image'&&sceneTree.drag.started)return false;
 if(areaEditor.tool||transitionDraft&&transitionDraft.phase!=='awaitingCreate')return false;
 if(obstacleEditor.editing()&&(obstacleEditor.mode.value!=='select'||obstacleEditor.nodeDrag||obstacleEditor.selectionDrag||obstacleEditor.eraseDrag))return false;
 const mode=mapTools.mode;
 if(mapTools.gesture||mapTools.wizard||mode==='pen'||mode==='area'||mode==='areaGeometry')return false;
 const type=drag?.type;
 if(type==='element'||type==='assetGroup'||type==='assetArea'||type==='transitionTransform'||type==='tokenGroup')return false;
 return !document.querySelector('dialog:modal');
}
function lookToolAvailable(){return !!state?.vision&&!actionTargetPicker.request&&tokenInputAvailable();}
function combatOwnTurn(token){const v=state?.initiative;return !v?.inCombat||(!v.maneuver&&!combatTokenError(state,token)&&(v.movementPolicy?.allowOutsideTurn||v.active===token?.id));}
function lookAngleForToken(token){return state?.vision?.angles?.[token?.id]??(visionProbe?.id===token?.id?visionProbe?.angle:undefined)??(visionVisual.angleOverride||undefined);}
function canTurnLook(token){const angle=lookAngleForToken(token);return !!(token&&state?.vision&&Number.isFinite(angle)&&angle<360&&canMove(token)&&token.floorId===currentFloorID);}
function probeLookAngle(token){if(token&&state?.vision&&isEditorView()&&lookAngleForToken(token)===undefined&&visionProbe?.id!==token.id){if(send({type:'visionAngle',sceneId:state.scene.id,tokenId:token.id}))visionProbe={id:token.id};}}
function queuedPose(token){
 if(!token||!state?.initiative?.inCombat&&tokenMovementError(state,token))return null;
 const queue=positionOutbox?.data.queue||[];let pose=null;
 for(let i=queue.length-1;i>=0;i--){const c=queue[i];if(c.type==='final'&&c.sceneId===state?.scene?.id&&c.token?.id===token.id&&currentTokenPosition(c,token,state?.initiative?.realtimeMoveEpoch)&&(c.previewRevision||0)===(state?.previewRevision||0)){pose=c.token;break;}}
 return pose;
}
function pendingLookAngle(token){
 if(!token)return 0;
 if(aimSession?.context===controlContext(token))return aimSession.steering.angle;
 const queue=positionOutbox?.data.queue||[];
 for(let i=queue.length-1;i>=0;i--){const c=queue[i];if((c.type==='visionDirectionFinal'||c.type==='final')&&currentTokenPosition(c,token,state?.initiative?.realtimeMoveEpoch)&&c.sceneId===state?.scene?.id&&c.token?.id===token.id&&(c.previewRevision||0)===(state?.previewRevision||0)&&Number.isFinite(c.lookAngle))return c.lookAngle;}
 const eye=state?.vision?.floorId===token.floorId?state.vision.predictionEyes?.find(e=>e.id===token.id):null;
 return confirmedLookHeading(token,eye);
}
function cursorWorld(){return controlCursor?{x:camera.x+controlCursor.x/camera.scale,y:camera.y+controlCursor.y/camera.scale}:null;}
function setControlCursor(e){const p=point(e);controlCursor=p.x>=0&&p.y>=0&&p.x<=viewport.w&&p.y<=viewport.h?p:null;}
function resetTokenControls(){transitionFollow=null;moveKeys.clear();rpgContext='';controlCursor=null;aimSession=null;planPan=null;controlFrame=0;if(drag?.type==='token'||drag?.type==='vision')drag=null;}
function sendLookPreview(a,token,now,angle,at){
 if(send({type:'visionDirectionPreview',motion:motionInput(a,state,false,at),realtimeMoveEpoch:state.initiative?.realtimeMoveEpoch||0,token:{id:token.id,floorId:token.floorId},expectedTransitionRevision:a.transitionRevision,lookAngle:angle})){
  a.network=angle;a.lastSent=now;a.sent=true;a.turn=null;
 }
}
function commitIdleAim(a){
 const token=state?.tokens?.[a.id],revision=token?.transitionRevision||0;
 if(!token||a.context!==controlContext(token)||a.transitionRevision!==revision||!canTurnLook(token)||paidTurn(state)||!combatOwnTurn(token)||!positionOutbox)return false;
 if(a.turn&&!positionOutbox.data.queue.length)sendLookPreview(a,token,a.lastSent,a.turn.angle,a.turn.at);
 return commitAimHeading(a,angle=>queueTransform('visionDirectionFinal',{motion:motionInput(a,state,true),realtimeMoveEpoch:state.initiative?.realtimeMoveEpoch||0,token:{id:token.id,floorId:token.floorId},expectedTransitionRevision:revision,lookAngle:angle,previewRevision:state.previewRevision||0}));
}
function flushIdleAim(){
 const a=aimSession;aimSession=null;if(!a)return;
 commitIdleAim(a);dirty=true;
}
function stopTokenControlContext(){transitionFollow=null;flushIdleAim();moveKeys.clear();rpgContext='';controlCursor=null;planPan=null;}
function freeLookAllowed(token){return followLook&&lookToolAvailable()&&canTurnLook(token)&&!paidTurn(state)&&combatOwnTurn(token)&&!confirmedCombatMoves.has(token.id)&&!outbox?.data.queue.some(actorCommandPending);}
function processIdleLook(now,dt,cameraPose){
 if(!controlCursor&&!aimSession)return;
 const token=controlledToken();if(token&&confirmedCombatMoves.has(token.id)){controlCursor=null;aimSession=null;return;}if(!token||drag||!freeLookAllowed(token)){if(aimSession)flushIdleAim();return;}
 if(aimSession&&(aimSession.context!==controlContext(token)||aimSession.transitionRevision!==(token.transitionRevision||0)))aimSession=null;
 const pos=cameraPose||queuedPose(token)||lookTokenPose(token),cursor=cursorWorld(),prior=aimSession?.steering.target??pendingLookAngle(token);
 if(!cursor&&!aimSession)return;
 const target=rpgContext
  ?rpgHeading(rpgView,pos,cursor,camera.scale,aimSession?.steering.angle??prior,rpgSettings.lookRadius)
  :cursorHeading(pos,cursor,camera.scale,prior);
 if(!aimSession){if(positionOutbox?.data.queue.length)return;aimSession={id:token.id,context:controlContext(token),transitionRevision:token.transitionRevision||0,start:prior,steering:steeringState(pos,prior),network:prior,lastSent:-Infinity,sent:false};dirty=true;}
 const a=aimSession;a.steering.target=target;const before=a.steering.angle,settling=smoothHeading(a.steering,dt);
 if(before!==a.steering.angle){
  if(!state.initiative?.inCombat)rememberTurn(a,before,a.steering.angle,a.network);
  a.poseAt=now;dirty=true;
 }
 const interval=state.initiative?.inCombat?80:420;
 if(!positionOutbox?.data.queue.length&&socket?.bufferedAmount<65536){
  if(a.turn&&now-a.lastSent>=50)sendLookPreview(a,token,now,a.turn.angle,a.turn.at);
  else if(now-a.lastSent>=interval&&headingDistance(a.network,a.steering.angle)>.75)sendLookPreview(a,token,now,a.steering.angle);
 }
 // Keep cursor ownership after settling. Server echoes must not become a
 // fresh starting angle while this local gesture is still active.
 if(!settling&&!positionOutbox?.data.queue.length){
  if(!cursor)flushIdleAim();
  else if(now-a.lastSent>=interval&&commitIdleAim(a))a.lastSent=now;
 }
}
function updateVisionHover(x,y){
 probeLookAngle(controlledToken());
 // The renderer handles overlap and fog. A circle test is enough to wake
 // the canvas, without sampling image opacity on every mouse move.
 const id=visualCandidates(x,y,x,y).find(token=>{
  const pose=visuals.get(token.id)||token;
  return token.floorId===currentFloorID&&(token.opacity??1)>0&&visualHit(token,x,y)&&!hiddenByVision(pose.x,pose.y);
 })?.id||'';
 if(id!==visionHoverID){visionHoverID=id;dirty=true;}
}
function toggleFollowLook(){followLook=!followLook;saveControlPreference('look',followLook);if(!followLook)flushIdleAim();if(drag?.combat&&drag.input==='keys')drag.pointerDirty=true;if(drag?.steering){drag.steering.target=drag.steering.angle;drag.steering.anchorX=drag.x;drag.steering.anchorY=drag.y;}dirty=true;}
function canFollowTransition(token,continuing=false){
 return (continuing||followCamera&&(!rpgContext||!rpgView.paused))&&!pendingActiveSwitch&&!previewSwitchPending&&token&&canMove(token)&&
  token.id===(selected||state.activeTokenId)&&(isEditorView()||token.id===state.activeTokenId);
}
// Freeze outgoing movement while the authoritative exit and its geometry load.
function acceptTokenTransition(previous,target){
 if(!previous||!target?.transitionRevision||target.transitionRevision<=(previous.transitionRevision||0)||transitionFollow?.target.id===target.id&&transitionFollow.target.transitionRevision>=target.transitionRevision)return;
 const id=target.id,gesture=drag?.type==='token'&&drag.id===id?drag:null;
 const at=gesture&&!gesture.combat?gesture:queuedPose(previous)||visuals.get(id)||previous;
 const resume=gesture&&!gesture.combat&&(gesture.input==='keys'||gesture.input==='move')?gesture:null;
 if(gesture){drag=null;if(!resume)moveKeys.clear();planPan=null;}
 if(aimSession?.id===id)aimSession=null;
 visuals.delete(id);confirmedCombatMoves.delete(id);movingTokens.delete(id);
 if(previous.floorId!==currentFloorID||!canFollowTransition(previous,!!resume)){if(resume)moveKeys.clear();return;}
 if(resume?.input==='move')resume.pendingCursor={x:(resume.pointerX+resume.dx-camera.x)*camera.scale,y:(resume.pointerY+resume.dy-camera.y)*camera.scale};
 transitionFollow={target,view:transitionView(camera,viewport,at,target),rpg:rpgContext===controlContext(previous),resume,expires:performance.now()+8000};
 dirty=true;
}
function applyTransitionFollow(){
 const {target,view,rpg,resume}=transitionFollow;
 const listed=navigationToken(target.id);
 if(!canFollowTransition(listed,!!resume)||drag?.type==='pan'||listed.transitionRevision>target.transitionRevision||
    performance.now()>transitionFollow.expires||
    (isEditorView()&&!state.floors?.[target.floorId])){
  transitionFollow=null;moveKeys.clear();dirty=true;return;
 }
 if(target.floorId!==currentFloorID){
  if(isEditorView()&&!regionInFlight)setFloor(target.floorId,true,view);
  return;
 }
 const token=state.tokens[target.id];
 if(!token||token.transitionRevision!==target.transitionRevision){
  if(!token&&!regionInFlight&&regionContains(state.region,view)){transitionFollow=null;moveKeys.clear();dirty=true;}
  return;
 }
 transitionFollow=null;
 resetMapPan();camera.x=view.left;camera.y=view.top;
 visuals.delete(target.id);visionFollow=null;visionPredictor.clear();visionMask.polish.invalidate();
 if(rpg)rpgContext=controlContext(token);
 if(resume&&!resume.released&&(resume.input!=='keys'||moveKeys.size>0)){
  const angle=token.lookAngle??resume.angle??0;
  const dx=Number.isFinite(resume.pointerX)?resume.pointerX-resume.x:0,dy=Number.isFinite(resume.pointerY)?resume.pointerY-resume.y:0;
  drag={...resume,motionClock:null,motionStart:performance.now(),floorId:token.floorId,expectedTransitionRevision:token.transitionRevision||0,previewRevision:state.previewRevision||0,x:token.x,y:token.y,networkX:token.x,networkY:token.y,networkAngle:angle,angle,startAngle:angle,steering:steeringState(token,angle),pointerX:token.x+dx,pointerY:token.y+dy,pointerDirty:resume.input==='move',moved:false,angleTouched:false};
  if(resume.input==='move'&&resume.pendingCursor){drag.dx=camera.x+resume.pendingCursor.x/camera.scale-drag.pointerX;drag.dy=camera.y+resume.pendingCursor.y/camera.scale-drag.pointerY;delete drag.pendingCursor;}
  controlFrame=performance.now();
 }
 scheduleViewportSave();dirty=true;
}
function pauseRpgCamera(){
 if(rpgContext&&followCamera)rpgView.paused=true;
}
function toggleFollowCamera(){
 followCamera=rpgView.paused||!followCamera;
 rpgView.paused=false;rpgView.x=rpgView.y=0;
 saveControlPreference('camera',followCamera);dirty=true;
}
function startLookDrag(e){
 const token=controlledToken();if(!e.shiftKey||e.altKey||e.ctrlKey||e.metaKey||e.button!==0||!paidTurn(state)||!lookToolAvailable()||!token)return false;
 e.preventDefault();captureMapPointer(e);
 if(!canTurnLook(token)){probeLookAngle(token);toast('Направление взгляда недоступно');return true;}
 if(!combatOwnTurn(token)){toast('Сейчас не ваш ход');return true;}
 beginTokenDrag(token,token.x,token.y,isEditorView(),'look');if(drag?.input==='look'){drag.angle=cursorHeading(drag,cursorWorld(),camera.scale,drag.angle);drag.pointerDirty=true;processTokenDrag();}return true;
}
function visionPresentationContext(view){return JSON.stringify([view?.mode,view?.floorId,!!view?.hideOutsideVision,view?.fog?.id,!!view?.predictionGeometryPublic,view?.predictionEyes?.map(e=>e.id)]);}
function predictionContext(){return JSON.stringify([state?.scene?.id,currentFloorID,state?.previewRevision||0,!!state?.playerPreview,state?.activeTokenId,isEditorView()]);}
function confirmedVisionPose(now){
 if(!confirmedCombatMoves.size||!state?.vision?.predictionEyes?.length||state.vision.floorId!==currentFloorID)return null;
 for(const [id,move] of confirmedCombatMoves){
  const token=state.tokens?.[id];if(!token||token.floorId!==currentFloorID||!canMove(token)||!state.vision.predictionEyes.some(e=>e.id===id))continue;
  const at=confirmedCombatPose(move,now);
  return {id,floorId:token.floorId,x:at.x,y:at.y,heading:at.heading??(token.lookAngle||0),confirmed:true,done:at.done};
 }
 return null;
}
function predictionPose(now,confirmedPose=confirmedVisionPose(now)){
 if(!state?.vision||previewSwitchPending||pendingActiveSwitch||socket?.readyState!==WebSocket.OPEN){visionFollow=null;return null;}
 const context=predictionContext(),eyes=state.vision.predictionEyes;
 if(!eyes?.length||state.vision.floorId!==currentFloorID){visionFollow=null;return null;}
 const eligible=id=>{const t=state.tokens?.[id];return t&&t.floorId===currentFloorID&&canMove(t)&&eyes.some(e=>e.id===id)?t:null;};
 // The accepted manoeuvre owns both position and heading for this frame.
 const stableContour=id=>!!(state.vision.predictionGeometry&&(isEditorView()||state.vision.predictionGeometryPublic===true)&&eyes.some(e=>e.id===id&&(e.angle<360||state.vision.fog)));
 const passagePrediction=token=>hasMovementPassage(state,token)||visionFollow?.context===context&&visionFollow.id===token.id&&visionFollow.passage;
 const unconfirmedCrossing=(token,pose)=>!isEditorView()&&(token.x!==pose.x||token.y!==pose.y)&&passagePrediction(token)&&tokenPathHitsObstacle(state,currentFloorID,token,pose);
 if(confirmedPose){confirmedPose.stable=stableContour(confirmedPose.id);visionFollow={context,id:confirmedPose.id,until:now+500};return confirmedPose;}
 let t=null,pose=null;
 if(drag?.type==='token'&&!drag.combat&&drag.floorId===currentFloorID&&drag.sceneId===state.scene.id&&(t=eligible(drag.id))){
  pose={id:t.id,floorId:t.floorId,x:drag.x,y:drag.y,heading:Number.isFinite(drag.angle)?drag.angle:pendingLookAngle(t)};
 }else if(drag?.combat){visionFollow=null;return null;}
 else{
  // drawTokens already holds a queued final transform at its local position.
  // Hold the local heading until the ordered reliable receipt arrives too.
  const turns=positionOutbox?.data.queue||[],positions=turns;
  let turn=null,final=null;
  for(let i=turns.length-1;i>=0;i--){const c=turns[i];if((c.type==='visionDirectionFinal'||c.type==='final')&&currentTokenPosition(c,state.tokens[c.token?.id],state.initiative?.realtimeMoveEpoch)&&Number.isFinite(c.lookAngle)&&c.sceneId===state.scene.id&&(c.previewRevision||0)===(state.previewRevision||0)&&eligible(c.token?.id)){turn=c;break;}}
  for(let i=positions.length-1;i>=0;i--){const c=positions[i];if(c.type==='final'&&c.sceneId===state.scene.id&&(c.previewRevision||0)===(state.previewRevision||0)&&c.token?.floorId===currentFloorID&&currentTokenPosition(c,eligible(c.token.id),state.initiative?.realtimeMoveEpoch)){final=c;break;}}
  t=eligible(aimSession?.id||final?.token.id||turn?.token.id);
  if(t){const at=final?.token.id===t.id?final.token:visuals.get(t.id)||t;pose={id:t.id,floorId:t.floorId,x:at.x,y:at.y,heading:pendingLookAngle(t)};}
 }
 // Keep one consistent contour generator for the locally controlled eye.
 // Exact server confirmations must not toggle the presentation between two
 // differently sampled polygons. Restricted prediction remains clipped.
 if(pose){
  const crossing=unconfirmedCrossing(t,pose);
  visionFollow={context,id:pose.id,until:now+500,passage:crossing};
  if(crossing)return null;
  pose.stable=stableContour(pose.id);return pose;
 }
 // Follow the rendered position during reconciliation. For a controlled
 // eye with public/editor geometry, retain the same generator at rest too;
 // it uses the confirmed eye heading after local control is released.
 if(visionFollow?.context===context&&(t=eligible(visionFollow.id))){
  const v=visuals.get(t.id)||t,stable=stableContour(t.id)&&controlledToken()?.id===t.id;
  if((stable||now<=visionFollow.until&&Math.hypot(v.x-t.x,v.y-t.y)>.1)&&!unconfirmedCrossing(t,v))return {id:t.id,floorId:t.floorId,x:v.x,y:v.y,heading:pendingLookAngle(t),stable};
 }
 visionFollow=null;return null;
}
function beginTokenDrag(t,wx,wy,gm,input='move',keepBestiary=false){
 if(!t||socket?.readyState!==WebSocket.OPEN)return false;
 const sameFloor=t.floorId===currentFloorID;
 if(input==='move'){
  if(!gm)activatePlayerToken(t,false);
  else selectMapToken(t,keepBestiary);
 }
 if(selected!==t.id&&state.activeTokenId!==t.id||!sameFloor||!canMove(t)||pendingActiveSwitch)return false;
 const administrativeMove=input!=='look'&&gm&&mapTools.administrativeMovement();
 if(state.wallEditing){
  const reason='Движение приостановлено до окончания правки стен';
  if(input!=='keys'||movementNotice?.id!==t.id||movementNotice.text!==reason)showMovementNotice(t,reason,{x:wx,y:wy});
  return false;
 }
 const blocked=administrativeMove?'':input==='look'?combatTokenError(state,t):tokenMovementError(state,t);
 if(blocked){showMovementNotice(t,blocked,{x:wx,y:wy});return false;}
 const autonomous=npcPlayback.plans.get(t.id)?.pose;
 const queued=queuedPose(t);
 const initialAngle=(gm&&input==='move'&&!queued?autonomous?.heading:undefined)??pendingLookAngle(t);flushIdleAim();
 const combat=state.initiative?.inCombat&&!administrativeMove?movementContext(state,t):null;
 if(state.initiative?.maneuver){showMovementNotice(t,'Сначала разрешите проверку или завершите манёвр',{x:wx,y:wy});return false;}
 if(combat&&(!combatOwnTurn(t)||outbox?.data.queue.some(actorCommandPending)||positionOutbox?.data.queue.some(c=>c.type!=='visionDirectionFinal'||paidTurn(state))||confirmedCombatMoves.has(t.id))){showMovementNotice(t,!combatOwnTurn(t)?'Сейчас не ваш ход':'Дождитесь подтверждения предыдущего манёвра');return false;}
 if(!combat&&outbox?.data.queue.some(c=>c.type==='combatMove'))return false;
 movementNotice=null;
 const network=queued||autonomous||t,at=combat?t:queued||lookTokenPose(t);
 probeLookAngle(t);const steering=steeringState(at,initialAngle);
 if(input==='keys'&&!combat){
  const context=controlContext(t);
  if(rpgContext!==context||rpgView.paused)rpgView={x:0,y:0,lookLocked:false,paused:false};
  rpgContext=context;
 }else rpgContext='';
 drag={type:'token',input,motionStart:performance.now(),id:t.id,floorId:t.floorId,expectedTransitionRevision:t.transitionRevision||0,realtimeMoveEpoch:state.initiative?.realtimeMoveEpoch||0,sceneId:state.scene.id,previewRevision:state.previewRevision||0,combat,administrativeMove,dx:wx-at.x,dy:wy-at.y,x:at.x,y:at.y,networkX:combat?at.x:network.x,networkY:combat?at.y:network.y,networkAngle:initialAngle,pointerX:at.x,pointerY:at.y,pointerDirty:false,moved:false,angle:initialAngle,startAngle:initialAngle,steering,angleTouched:false};
 if(gm&&autonomous&&!queued&&!combat&&input==='move')drag.npcGrab=true;
 if(combat){drag.angle=combat.fromAngle;drag.startAngle=drag.angle;drag.steering=steeringState(at,drag.angle);}
 objectPresentation.hideHover();dirty=true;return true;
}
let mapFrame=null,framedTokens=null,toolPointer=null;
let editorClick=null,previousEditorClick=null;
// Pointer Events report a second mouse button as a move during a drag.
// Move the camera by the pointer delta, keeping the tool's world point fixed.
function panDuringToolDrag(e){
 if(!toolPointer||toolPointer.id!==e.pointerId)return false;
 const dx=e.clientX-toolPointer.x,dy=e.clientY-toolPointer.y;
 toolPointer.x=e.clientX;toolPointer.y=e.clientY;
 if(!e.buttons){toolPointer=null;return false;}
 if(drag?.type==='pan'||!(spacePressed||mapTools.hand&&!toolPointer.hand||e.buttons&4))return false;
 if(dx||dy){
  pauseRpgCamera();camera.x-=dx/camera.scale;camera.y-=dy/camera.scale;
  scheduleViewportSave();dirty=true;
 }
 return true;
}
function startAssetFrame(pos){
 const hit=elementsAtPoint(state,currentFloorID,pos.x,pos.y,sceneRenderIndex).find(item=>editableAsset(state,item,currentFloorID));
 drag={type:'assetArea',floorId:currentFloorID,start:pos,current:pos,base:[...selectedAssets],hit:hit?.id,moved:false};
 dirty=true;
}
function editorPanel(){
 if(sceneUI.current==='properties')return selectedTransition?'transitions':'media';
 return sceneUI.current;
}
function startControlFrame(e){
 const pos=npcMapPoint(e),gm=isEditorView();
 captureMapPointer(e);e.preventDefault();
 // Keep the frame native to the active editor, even with the hand selected.
 if(gm&&!drag&&!actionTargetPicker.request){
  if(npcManager.canFrame&&npcManager.down(e,pos))return;
  if(!e.altKey&&obstacleEditor.editing()&&obstacleEditor.pointerDown(e,pos))return;
  if(!e.altKey&&areaEditor.tool&&areaEditor.down(e,pos))return;
  if(sceneUI.role==='build'&&!bestiary.opened&&!transitionDraft&&(assetAreaTool||editorPanel()==='media')){
   startAssetFrame(pos);return;
  }
 }
 mapFrame={id:e.pointerId,start:pos,current:pos,token:targetedTokenAt(pos.x,pos.y),add:!!e.shiftKey,
  catalogue:gm&&bestiary.opened&&!bestiary.work&&!bestiary.pending};
 dirty=true;
}
function finishTokenFrame(e){
 const {start,token,add,catalogue}=mapFrame,end=npcMapPoint(e);
 mapFrame=null;dirty=true;
 const moved=Math.hypot(start.x-end.x,start.y-end.y)*camera.scale>5;
 const ids=[];
 if(moved){
  const catalog=isEditorView()?state.tokenCatalog||state.tokens:state.tokens;
  for(const id in catalog){
   const t=catalog[id];
   if(t.floorId!==currentFloorID||catalogue&&(!t.characterInstanceId||t.opacity===0))continue;
   const p=visuals.get(t.id)||t;
   if((p.x-start.x)*(p.x-end.x)<=0&&(p.y-start.y)*(p.y-end.y)<=0)ids.push(t.id);
  }
 }else if(token?.floorId===currentFloorID)ids.push(token.id);
 if(catalogue&&bestiary.opened){
  const mode=!moved&&ids.length?'toggle':add?'add':'replace';
  bestiary.showKeys('scene','',ids.map(id=>'t:'+id),mode);
 }
 else framedTokens=ids.length?new Set(ids):null;
}
function queueTokenBatch(box,commands){
 if(!commands.length||!box||stopped)return false;
 try{box.enqueueMany(commands);return true;}
 catch(error){fatal('Не удалось сохранить группу команд в браузере','outbox.write_failed',error);return false;}
}
function selectMapToken(token,keepBestiary=false){
 select(token.id,keepBestiary);
 if(selected===token.id&&token.floorId!==currentFloorID)setFloor(token.floorId,true);
}
function openSceneToken(floor,token){
 if(!isEditorView()||transitionDraft||!confirmLeaveEdit(()=>openSceneToken(floor,token)))return;
 if(!bestiary.opened)showBestiary(false,floor);
 else if(floor!==currentFloorID)setFloor(floor);
 bestiary.explorer.openTokens(floor,token);
}
function mapAssetAt(x,y,transforms=elementPreviewTransforms(state.scene.id,positionOutbox?.data.queue,drag)){
 // Follow the visible stack, including the floor seen through transparent pixels.
 for(const {floor,alpha} of compositeFloors(state,currentFloorID).reverse()){
  if(alpha<=0)continue;
  for(const item of elementsAtPoint(state,floor.id,x,y,sceneRenderIndex,false,transforms)){
   if(!assetLocked(state,item)&&elementAlphaAt(item,x,y)!==0)return item;
  }
 }
 return null;
}
function pickMapAsset(element){
 selectElement(element.id,null,sceneUI.current==='properties'&&!selectedTransition);
 if(selectedElement===element.id&&element.floorId!==currentFloorID)setFloor(element.floorId,true);
}
function editorOverlayAt(x,y){
 const panel=editorPanel();
 // The character tool has already handled its own tokens. Give an active
 // transition priority over a token standing inside its endpoint.
 const token=panel!=='bestiary'&&targetedTokenAt(x,y);
 const hit=(!token||panel==='transitions')&&transitionHit(state,currentFloorID,x,y,camera.scale,selectedTransition,selectedTransitionKey);
 if(hit)return {panel:'transitions',id:hit.transition.id,key:hit.key,part:hit.part};
 if(token)return {panel:'bestiary',id:token.id,floorId:token.floorId};
 if(panel==='obstacles')return null;
 const wall=obstacleEditor.showWalls
  ?obstacleEditor.nearestSegment({x,y},obstacleEditor.geometry(),10/camera.scale)
  :state.actionDoors?.length&&actionDoorAt(state,currentFloorID,x,y,camera.scale)?.id;
 return wall?{panel:'obstacles',id:wall}:null;
}
function editorTargetAt(x,y){
 const overlay=editorOverlayAt(x,y);
 if(overlay)return overlay;
 const element=mapAssetAt(x,y);
 return element&&{panel:'media',id:element.id,floorId:element.floorId};
}
function openEditorTarget(target){
 const {panel,id,floorId,key,part}=target;
 if(panel==='bestiary')return openSceneToken(floorId,id);
 if(panel==='media')return pickMapAsset(target);
 if(!confirmLeaveEdit(()=>openEditorTarget(target)))return;
 if(panel==='transitions'){
  if(!state?.transitions?.[id])return;
  if(editorPanel()!=='transitions')setTransitionsOpen(true);
  if(part==='navigate')focusTransitionPoint(id,key);
  else selectTransition(id,key);
 }else if(panel==='obstacles'&&obstacleEditor.geometry().segments[id])showSidebarSection('obstacles',id);
}
function rememberEditorClick(e,target){
 if(!target||e.shiftKey||sceneUI.role!=='build'||!isEditorView()||transitionDraft||pendingGeometry||
    actionTargetPicker.request||mapTools.mode||npcManager.mode||bestiary.pending||bestiary.work||assetAreaTool)return;
 editorClick={...target,source:sceneUI.current,scene:state.scene.id,floor:currentFloorID};
}
function pickAfterPan(e){
 if(!isEditorView()||transitionDraft||actionTargetPicker.request||pendingGeometry)return;
 const {x,y}=npcMapPoint(e);
 if(sceneUI.role==='game'){
  const token=targetedTokenAt(x,y);
  if(token)selectMapToken(token);
  return;
 }
 const panel=editorPanel();
 if(panel==='obstacles'){
  if(!obstacleEditor.editing()||obstacleEditor.mode.value!=='select'||obstacleEditor.pending)return;
  if(obstacleEditor.selectAt({x,y},e.shiftKey))return;
 }
 const target=editorTargetAt(x,y);
 if(!target){
  if(panel==='transitions'&&selectedTransition)selectTransition('');
  return;
 }
 if(target.panel==='bestiary'&&panel==='sheet')return selectMapToken(target);
 if(target.panel===panel)return openEditorTarget(target);
 rememberEditorClick(e,target);
}
function pickBestiaryToken(e){
 const start=npcMapPoint(e),token=targetedTokenAt(start.x,start.y);
 captureMapPointer(e);e.preventDefault();
 if(!token){
  startMapPan(e,()=>{
   if(sceneUI.role==='build'&&isEditorView())rememberEditorClick(e,editorTargetAt(start.x,start.y));
   if(bestiary.opened&&bestiary.tab==='scene'&&bestiary.explorer.selection.size){
    bestiary.explorer.clearSelection();bestiary.syncSelection();
   }
  });
  return;
 }
 if(sceneUI.role==='game')return beginTokenDrag(token,start.x,start.y,true);
 if(token.floorId!==currentFloorID)return openSceneToken(token.floorId,token.id);
 const key='t:'+token.id;
 const held=bestiary.loaded&&bestiary.tab==='scene'&&bestiary.explorer.selection.has(key);
 if(!held)bestiary.showKeys('scene','',[key]);
 // Defer collapsing an existing selection until we know this was a click.
 drag={type:'tokenGroup',pointerId:e.pointerId,start,key,held,tokenId:token.id,floorId:currentFloorID,revision:token.transitionRevision||0};
}
function moveBestiaryTokens(e){
 const g=drag;
 if(g.pointerId!==e.pointerId)return;
 const point=npcMapPoint(e),dx=point.x-g.start.x,dy=point.y-g.start.y;
 if(!g.members){
  if(Math.hypot(dx,dy)*camera.scale<4)return;
  drag=null;
  const token=state?.tokens?.[g.tokenId];
  if(!token||!bestiary.opened||!isEditorView()||!canMove(token)||token.floorId!==currentFloorID||g.floorId!==currentFloorID||
     (token.transitionRevision||0)!==g.revision||g.held&&!bestiary.explorer.selection.has(g.key))return;
  const entries=g.held?bestiary.selected().filter(item=>item.floorId===currentFloorID):[];
  if(entries.length<2){
   if(beginTokenDrag(token,g.start.x,g.start.y,true,'move',true)){
    drag.pointerX=point.x-drag.dx;drag.pointerY=point.y-drag.dy;drag.pointerDirty=true;
   }
   return;
  }
  if(entries.length>512)return toast('Выберите до 512 токенов за один раз');
  const administrativeMove=mapTools.administrativeMovement();
  if(state.wallEditing||state.initiative?.maneuver)return toast('Дождитесь окончания редактирования стен или манёвра');
  if(!administrativeMove&&state.initiative?.inCombat)return toast('Для переноса группы в бою включите административное перемещение');
  const members=new Map();
  for(const entry of entries){
   const t=navigationToken(entry.tokenId);
   if(!t||t.characterInstanceId!==entry.id||t.floorId!==currentFloorID||!canMove(t))return toast('Состав группы изменился. Выделите токены заново');
   const from=visuals.get(t.id)||t;
   members.set(t.id,{x:from.x,y:from.y,revision:t.transitionRevision||0,characterId:entry.id});
  }
  drag={...g,members,administrativeMove,sceneId:state.scene.id,previewRevision:state.previewRevision||0,
   realtimeMoveEpoch:state.initiative?.realtimeMoveEpoch||0};
  objectPresentation.hideHover();pauseRpgCamera();
 }
 drag.dx=dx;drag.dy=dy;dirty=true;
}
function finishBestiaryTokens(e){
 if(drag.pointerId!==e.pointerId)return;
 moveBestiaryTokens(e);
 if(drag?.type==='token'){endDrag(true);return;}
 const g=drag;drag=null;dirty=true;
 if(!g||!bestiary.opened||!isEditorView()||g.floorId!==currentFloorID)return;
 if(!g.members){
  if(g.held)bestiary.showKeys('scene','',[g.key]);
  return;
 }
 const {sceneId,floorId,administrativeMove,realtimeMoveEpoch,previewRevision}=g;
 if(!g.dx&&!g.dy)return;
 if(state.scene.id!==sceneId||state.wallEditing||state.initiative?.maneuver||!administrativeMove&&state.initiative?.inCombat||
    (state.previewRevision||0)!==previewRevision||(state.initiative?.realtimeMoveEpoch||0)!==realtimeMoveEpoch||
    mapTools.administrativeMovement()!==administrativeMove)return toast('Условия перемещения изменились. Повторите перенос группы');
 const commands=[];
 for(const [id,from] of g.members){
  const t=navigationToken(id),token={id,floorId,x:from.x+g.dx,y:from.y+g.dy};
  if(!t||!canMove(t)||t.characterInstanceId!==from.characterId||t.floorId!==floorId||(t.transitionRevision||0)!==from.revision)return toast('Состав группы изменился. Повторите выделение');
  if(!administrativeMove&&(tokenMovementError(state,t)||!canMoveTokenSegment(state,floorId,from,token,{ignoreAreas:true})))return toast('Один из персонажей не может пройти. Группа осталась на месте');
  commands.push({type:'final',sceneId,token,expectedTransitionRevision:from.revision,realtimeMoveEpoch,
   administrativeMove,previewRevision,battleContext:state.battleContext});
 }
 queueTokenBatch(positionOutbox,commands);
}
canvas.onpointerdown=e=>{
 previousEditorClick=editorClick;editorClick=null;
 sceneTree.closeFloorVisibility();hideAreaInspection();setControlCursor(e);if(!state||previewSwitchPending)return;
 if(transitionFollow||mapFrame)return;
 if(toolPointer?.id===e.pointerId)toolPointer=null;
 const frame=e.button===0&&(e.ctrlKey||e.metaKey);
 const forcedPan=e.button===1||e.button===0&&!frame&&(spacePressed||e.shiftKey&&bestiary.opened);
 const bestiaryInput=e.button===0&&!e.altKey&&bestiary.opened&&isEditorView()&&!actionTargetPicker.request&&!transitionDraft;
 const pan=forcedPan||e.button===0&&!frame&&mapTools.hand&&!bestiaryInput;
 if(drag?.input==='keys'){
  if(drag.combat){if(drag.commitWhenPreview)return;if(frame){startControlFrame(e);return;}if(pan){captureMapPointer(e);e.preventDefault();planPan={id:e.pointerId,at:point(e),x:camera.x,y:camera.y};return;}if(e.button===0&&!e.altKey){e.preventDefault();if(followLook&&canTurnLook(state.tokens[drag.id]))drag.angle=cursorHeading(drag,cursorWorld(),camera.scale,drag.angle);drag.pointerDirty=true;endDrag(true);return;}return;}
  moveKeys.clear();endDrag(true);
 }
 if(drag||obstacleEditor.nodeDrag||obstacleEditor.eraseDrag||obstacleEditor.rectangleDrag||obstacleEditor.selectionDrag||mapTools.gesture)return;
 if(actionTargetPicker.request&&e.button===2){e.preventDefault();return;}
 if(e.button===0||e.button===1)flushIdleAim();
 const canSelectToken=token=>token&&(canMove(token)||state.playerPreview&&!token.hidden);
 if(frame){startControlFrame(e);return;}
 if(pan){
  const pick=!forcedPan&&!e.altKey&&isEditorView()&&!actionTargetPicker.request&&!transitionDraft&&!mapTools.combatTracker.picking;
  captureMapPointer(e);startMapPan(e,pick?()=>pickAfterPan(e):undefined);return;
 }
 if(e.button===0&&framedTokens){framedTokens=null;dirty=true;}
 if(e.button===0)toolPointer={id:e.pointerId,x:e.clientX,y:e.clientY,hand:!!mapTools.hand};
 if(bestiary.pending){
  e.preventDefault();
  if(e.button===0)bestiary.complete(bestiary.pending,e);
  if(e.button===2)bestiary.cancel();
  return;
 }
 if(e.button===0&&mapTools.combatTracker.picking&&isEditorView()){
  const p=point(e),token=targetedTokenAt(camera.x+p.x/camera.scale,camera.y+p.y/camera.scale,true);
  captureMapPointer(e);startMapPan(e);
  drag.pickToken=token?.id;
  return;
 }
 if((npcManager.mode||npcManager.canFrame&&!actionTargetPicker.request)&&npcManager.down(e,npcMapPoint(e))){captureMapPointer(e);e.preventDefault();return;}
 if(isEditorView()&&bestiary.opened&&!actionTargetPicker.request&&!transitionDraft){
  if(bestiary.work?.paint?.down(e)){captureMapPointer(e);e.preventDefault();return;}
  if(bestiaryInput&&!bestiary.work&&(!mapTools.mode||mapTools.hand))return pickBestiaryToken(e);
  if(bestiaryInput&&mapTools.hand){captureMapPointer(e);startMapPan(e);return;}
 }
 if(state.vision&&startLookDrag(e))return;
 if(actionTargetPicker.request&&e.button===0){
  e.preventDefault();const p=point(e),x=camera.x+p.x/camera.scale,y=camera.y+p.y/camera.scale;
  if(actionTargetPicker.request.preparation){actionTargetPicker.choosePoint({floorId:currentFloorID,x,y});dirty=true;return;}
  const objectMode=actionTargetPicker.selector==='select(object)',pointMode=actionTargetPicker.selector==='select(point)',doorMode=actionTargetPicker.selector==='select(door)';const token=objectMode||pointMode||doorMode?null:targetedTokenAt(x,y),object=objectMode?targetedObjectAt(x,y):null,door=doorMode?actionDoorAt(state,currentFloorID,x,y,camera.scale):null;
  if(object?.loading){diag('info','action.target_deferred',{reason:'object_image_loading'});toast('Подождите загрузки изображения объекта');dirty=true;return;}
  // The guide is a local preview; the authoritative range and target checks run on actionExecute.
  if(pointMode||object||door){
   const aim=actionGuideStatus({x,y,token,object,door});
   if(aim.blocked){dirty=true;return;}
   if(pointMode&&directionalArea(actionTargetPicker.areaForm)&&!aim.allowed&&aim.meters===null){toast(aim.label);dirty=true;return;}
   if(pointMode&&actionTargetPicker.request.movement&&!aim.allowed){toast(aim.label);dirty=true;return;}
  }
  if(token&&(actionTargetPicker.request.movement||actionTargetPicker.request.onAdmissions)){
   const aim=actionGuideStatus({x,y,token});
   const invalidMove=actionTargetPicker.request.movement&&!aim.allowed&&!aim.uncertain&&actionTargetPicker.acceptsTarget(token.characterInstanceId,token.id);
   if(aim.blocked||invalidMove){toast(aim.label);dirty=true;return;}
  }
  if(doorMode)actionTargetPicker.chooseDoor(door);else if(pointMode)actionTargetPicker.choosePoint({floorId:currentFloorID,x,y});else actionTargetPicker.choose(objectMode?(object?.id||''):(token?.characterInstanceId||''),token?.id||'');targetHover=null;dirty=true;return;
 }
 if(mapTools.pointerDown(e))return;
 const p=point(e),wx=camera.x+p.x/camera.scale,wy=camera.y+p.y/camera.scale,gm=isEditorView(),building=gm&&sceneUI.role==='build';if(e.altKey&&e.button===0){e.preventDefault();updateObjectPointer(e,wx,wy);return;}objectPresentation.hideHover();captureMapPointer(e);
 if(pendingGeometry){e.preventDefault();return;}
 if(obstacleEditor.pointerDown(e,{x:wx,y:wy}))return;
 if(building&&areaEditor.down(e,{x:wx,y:wy})){e.preventDefault();return;}
 if(e.button!==0)return;
 if(building&&assetAreaTool){startMapPan(e);return;}
 if(gm&&transitionDraft){
  if(transitionDraft.phase!=='awaitingCreate')beginTransitionPlacement(e,wx,wy);
  return;
 }
 if(!building){
  const token=targetedTokenAt(wx,wy);
  if(token&&(gm||canSelectToken(token)))beginTokenDrag(token,wx,wy,gm);
  else{selectElement(null);selectedTransition='';fillTransitionProperties();startMapPan(e);}
  return;
 }
 const panel=editorPanel();
 if(panel==='transitions'){
  const hit=transitionHit(state,currentFloorID,wx,wy,camera.scale,selectedTransition,selectedTransitionKey);
  if(hit?.part==='navigate'){focusTransitionPoint(hit.transition.id,hit.key);return;}
  if(hit){
   if(hit.transition.id!==selectedTransition||selectedTransitionKey!==hit.key)selectTransition(hit.transition.id,hit.key);
   if(selectedTransition===hit.transition.id&&selectedTransitionKey===hit.key){
    drag={type:'transitionTransform',id:selectedTransition,key:hit.key,part:hit.part,startEndpoint:cloneTransitionEndpoint(hit.transition[hit.key]),start:{x:wx,y:wy},moved:false};
   }
   dirty=true;return;
  }
 }
 if(panel==='sheet'){
  const token=targetedTokenAt(wx,wy);
  if(token){beginTokenDrag(token,wx,wy,true);return;}
 }
 if(panel!=='media'){
  startMapPan(e,()=>pickAfterPan(e));
  return;
 }
 const group=selectedAssetElements(),groupBox=group.length>1?groupBounds(group):null;
 if(groupBox&&Math.hypot(wx-groupBox.x,wy-(groupBox.top-28/camera.scale))<=10/camera.scale){drag={type:'assetGroup',mode:'rotate',elements:group.map(e=>({...e,transform:{...e.transform}})),pivot:groupBox,start:{x:wx,y:wy},moved:false};return;}
 const overlay=editorOverlayAt(wx,wy);
 if(overlay){startMapPan(e,()=>rememberEditorClick(e,overlay));return;}
 const transforms=elementPreviewTransforms(state.scene.id,positionOutbox?.data.queue,drag);
 const chosen=group.length<=1?previewElement(state.elements?.[selectedElement],transforms):null;
 const handle=chosen&&editableAsset(state,chosen,currentFloorID)?elementHandleAt(chosen,wx,wy,camera.scale,elementRotationAllowed(chosen)):null;
 const element=handle?chosen:mapAssetAt(wx,wy,transforms);
 if(element){
  if(group.length>1&&selectedAssets.has(element.id)){drag={type:'assetGroup',mode:'move',elements:group.map(e=>({...e,transform:{...e.transform}})),pivot:groupBox,start:{x:wx,y:wy},moved:false};dirty=true;return;}
  pickMapAsset(element);
  if(selectedElement===element.id&&element.floorId===currentFloorID){
   const transform=element.transform;
   drag={type:'element',id:element.id,mode:handle||'move',start:{...transform,pointerX:wx,pointerY:wy},pointerX:wx,pointerY:wy,transform:{...transform},moved:false};
  }
 }else{selectElement(null);selectedTransition='';fillTransitionProperties();startMapPan(e);}
 dirty=true;
};
// All entities share the same canvas. Require two completed clicks on the
// same target and let the browser decide the double-click interval.
canvas.ondblclick=e=>{
 const a=previousEditorClick,b=editorClick;
 if(!a||!b||a.source!==b.source||a.scene!==b.scene||a.floor!==b.floor||a.panel!==b.panel||
    a.id!==b.id||a.key!==b.key||a.floorId!==b.floorId)return;
 editorClick=null;
 e.preventDefault();
 openEditorTarget(b);
};
function discardMovement(stale){
 const unsent=new Set(),outgoing=renderDiagnostics.outgoing;
 if(outgoing?.queue.length)outgoing.remove(({command:c})=>{
  if(!c||c.administrativeMove||!['move','visionDirectionPreview','final','visionDirectionFinal'].includes(c.type)||!stale(c))return false;
  unsent.add(c);return true;
 });
 if(unsent.has(positionOutbox?.data.queue[0]))clearTimeout(positionCommandTimer);
 try{positionOutbox?.cancelPositions(stale,unsent);}catch(error){fatal('Не удалось обновить очередь перемещений','outbox.write_failed',error);}
}
function cancelStaleMovement(refreshPreview=true){
 if(state&&(positionOutbox?.data.queue.length||renderDiagnostics.outgoing?.queue.length))discardMovement(c=>{
  if(c.sceneId!==state.scene.id)return false;
  const token=state.tokens?.[c.token.id];
  return !token||!canMove(token)||(c.previewRevision||0)!==(state.previewRevision||0)||
   (c.expectedTransitionRevision??0)!==(token.transitionRevision||0)||(c.realtimeMoveEpoch||0)!==(state.initiative?.realtimeMoveEpoch||0)||
   (c.type==='move'||c.type==='final')&&(state.initiative?.inCombat||!!tokenMovementError(state,token));
 });
 if(drag?.type!=='token')return;const token=state?.tokens?.[drag.id];
 if(!token||!canMove(token)||drag.sceneId!==state.scene.id||drag.floorId!==currentFloorID||drag.previewRevision!==(state.previewRevision||0)|| (!drag.administrativeMove&&!drag.combat&&(drag.realtimeMoveEpoch||0)!==(state.initiative?.realtimeMoveEpoch||0))|| (drag.combat?!movementContextValid(state,drag,currentFloorID):state.initiative?.inCombat&&!drag.administrativeMove)){drag=null;moveKeys.clear();dirty=true;return;}
 const blocked=drag.administrativeMove?'':drag.input==='look'?combatTokenError(state,token):tokenMovementError(state,token);
 if(blocked){showMovementNotice(token,blocked,{x:drag.pointerX,y:drag.pointerY});drag=null;moveKeys.clear();dirty=true;return;}
 if(drag.combat&&refreshPreview){invalidateCrossingPreview();drag.pointerDirty=true;}
}
let movementPreviewNonce=0;
function invalidateCrossingPreview(){if(drag?.combat){drag.crossingPreview=null;drag.crossingModel=null;drag.crossingExactCandidate=null;drag.crossingGeneration=(drag.crossingGeneration||0)+1;drag.pointerDirty=true;}}
function acceptMovementGuides(msg){
 let changed=false;
 for(const field of ['movementWalls','movementAreas'])if(msg[field]!==undefined&&!sameVisibleData(state[field],msg[field])){state[field]=msg[field];changed=true;}
 if(changed)invalidateCrossingPreview();
}
function requestCrossingPreview(g,now){
 const required=g.movementStatus?.reason==='Расчёт пространственных эффектов';
 if(!required&&(!g.moved||!state?.initiative?.exitPreview||!g.movementStatus?.allowed)){g.crossingExactCandidate=null;return;}
 const key=movementPreviewKey(g);
 if(!required&&g.crossingPreview?.key===key)return;
 const plan=required?g.movementStatus.previewPlan:null;
 // A hidden or geometrically ambiguous crossing cannot be cached safely.
 // Wait for the pointer to settle, but never delay an explicit confirmation.
 if(!plan?.reusable){
  if(g.crossingExactCandidate?.key!==key)g.crossingExactCandidate={key,at:now};
  if(!g.commitWhenPreview&&now-g.crossingExactCandidate.at<120)return;
 }else g.crossingExactCandidate=null;
 if(g.crossingRequest&&now-g.crossingRequest.at<2000||now-(g.crossingLastSent??-Infinity)<100)return;
 const nonce=++movementPreviewNonce,angle=canTurnLook(state?.tokens?.[g.id])&&headingDistance(g.angle,g.combat.fromAngle)>.000001?normalizeHeading(g.angle):undefined;
 if(send({type:'movementPreview',sceneId:g.sceneId,token:{id:g.id,floorId:g.floorId,x:g.x,y:g.y},combatMove:g.combat,lookAngle:angle,ignoreObstacles:!!g.ignoreObstacles,previewRevision:g.previewRevision,movementPreviewId:nonce})){g.crossingRequest={nonce,key,planKey:plan?.key,reusable:!!plan?.reusable,at:now,generation:g.crossingGeneration||0};g.crossingLastSent=now;}
}
function updateRpgCamera(at,dt){
 if(followRpgCamera(rpgView,camera,viewport,at,controlCursor,rpgSettings,dt)){
  renderDiagnostics.count('camera_follow_steps');
  scheduleViewportSave();dirty=true;
 }
}
function processTokenDrag(now=performance.now(),elapsed=0){
 const g=drag;if(g?.type!=='token')return;const token=state?.tokens?.[g.id];
 if(!token||!canMove(token)||g.sceneId!==state.scene.id||g.floorId!==currentFloorID||g.previewRevision!==(state.previewRevision||0)){drag=null;moveKeys.clear();dirty=true;return;}
 const blocked=g.administrativeMove||g.input==='look'?'':tokenMovementError(state,token);
 if(blocked){
  showMovementNotice(token,blocked,{x:g.pointerX,y:g.pointerY});
  drag=null;moveKeys.clear();return;
 }
 const cone=canTurnLook(token),gm=isEditorView();
 if(g.combat){
  if(!movementContextValid(state,g,currentFloorID)){drag=null;moveKeys.clear();dirty=true;return;}
  if(g.commitWhenPreview&&now-g.commitWhenPreview>2500){drag=null;moveKeys.clear();showMovementNotice(token,'Не получен расчёт перемещения',g);return;}
  if(g.commitWhenPreview&&g.pointerDirty){g.pointerDirty=false;g.movementStatus=movementStatus(state,g,characterWatch.snapshot,currentFloorID);if(g.movementStatus.reason!=='Расчёт пространственных эффектов'){g.commitWhenPreview=0;endDrag(true);return;}}
  if(!g.pointerDirty||g.commitWhenPreview){requestCrossingPreview(g,now);return;}g.pointerDirty=false;
  const from=g.combat.from;
  if(g.input!=='look'){
   const target={x:g.pointerX,y:g.pointerY};g.blockedPreview=null;const position=constrainTokenMovement(state,g.floorId,from,target,{ignoreObstacles:g.ignoreObstacles||hasMovementPassage(state,token)},(point,limit)=>{g.blockedPreview={point,target,t:limit.parameter,walls:!!limit.walls};});
   if(position){g.x=position.x;g.y=position.y;}
   if(g.input==='keys'&&followLook&&cone&&controlCursor&&!planPan)g.angle=cursorHeading(g,cursorWorld(),camera.scale,g.angle);
  }
  g.moved=g.x!==from.x||g.y!==from.y||cone&&headingDistance(g.angle,g.combat.fromAngle)>.000001;
  g.movementStatus=movementStatus(state,g,characterWatch.snapshot,currentFloorID);requestCrossingPreview(g,now);dirty=true;return;
 }
 const pointerDirty=g.pointerDirty;
 if(!g.npcGrab&&!g.moved&&pointerDirty){
  const autonomous=npcPlayback.plans.get(g.id)?.pose;
  if(autonomous){
   const dx=autonomous.x-g.x,dy=autonomous.y-g.y;
   g.x=g.networkX=autonomous.x;g.y=g.networkY=autonomous.y;
   g.dx-=dx;g.dy-=dy;g.pointerX+=dx;g.pointerY+=dy;
  }
 }
 const beforeX=g.x,beforeY=g.y,beforeAngle=g.angle;
 if(pointerDirty){
  g.pointerDirty=false;const target={x:g.pointerX,y:g.pointerY},from={x:g.networkX,y:g.networkY};
  let wallContact=false;
  const position=constrainTokenMovement(state,g.floorId,from,target,{ignoreAreas:gm,ignoreObstacles:g.administrativeMove||g.ignoreObstacles||hasMovementPassage(state,token)},()=>{
   wallContact=true;
   showMovementNotice(token,'Путь перекрыт',target);
  });
  if(position){
   g.x=position.x;g.y=position.y;
   if(!wallContact&&movementNotice?.id===g.id&&(g.x!==beforeX||g.y!==beforeY))movementNotice=null;
  }
  if(g.input!=='keys'&&cone)movementHeading(g.steering,g,camera.scale,followLook);
 }
 if(g.input==='keys'&&followCamera&&rpgContext&&!rpgView.paused)updateRpgCamera(g,elapsed);
 if(!pointerDirty&&!cone)return;
 if(cone){
  if(g.input==='keys'&&followLook)g.steering.target=rpgHeading(rpgView,g,cursorWorld(),camera.scale,g.steering.angle,rpgSettings.lookRadius);
  if(followLook)smoothHeading(g.steering,Math.min(.05,elapsed));else g.steering.target=g.steering.angle;
  g.angle=g.steering.angle;
  if(g.angle!==beforeAngle&&!g.administrativeMove&&!state.initiative?.inCombat)rememberTurn(g,beforeAngle,g.angle,g.networkAngle);
  if(headingDistance(g.angle,g.startAngle)>.01)g.angleTouched=true;
 }
 if(g.x!==beforeX||g.y!==beforeY||g.angle!==beforeAngle){g.poseAt=now;g.moved=true;dirty=true;}
 const changed=g.x!==g.networkX||g.y!==g.networkY;
 const turnWithMove=g.administrativeMove&&changed&&g.angle!==g.networkAngle;
 const headingDue=cone&&g.angleTouched&&(g.turn||turnWithMove||headingDistance(g.angle,g.networkAngle)>.75&&now-(g.lastHeadingSent??-Infinity)>=260);
 const sentAngle=g.turn?.angle??g.angle;
 if(g.moved&&(changed||headingDue)&&now-lastMove>50&&!positionOutbox?.hasQueuedBehindInflight()&&socket?.bufferedAmount<65536&&send({type:'move',motion:motionInput(g,state),expectedTransitionRevision:g.expectedTransitionRevision,realtimeMoveEpoch:g.realtimeMoveEpoch,administrativeMove:!!g.administrativeMove,ignoreObstacles:!!g.ignoreObstacles,token:{id:g.id,floorId:g.floorId,x:g.x,y:g.y},...(headingDue?{lookAngle:normalizeHeading(sentAngle)}:{})})){
  g.networkX=g.x;g.networkY=g.y;lastMove=now;
  if(headingDue){g.networkAngle=sentAngle;g.lastHeadingSent=now;g.turn=null;}
  if(g.x!==g.pointerX||g.y!==g.pointerY)g.pointerDirty=true;
 }
}
function handleTokenControlKey(e){
 if(e.defaultPrevented||e.isComposing||e.ctrlKey||e.metaKey||e.altKey)return false;
 if(transitionFollow?.resume?.input==='keys'){
  if(e.key==='Escape'){moveKeys.clear();transitionFollow.resume.released=true;e.preventDefault();return true;}
  if(movementKeys.has(e.code)&&!transitionFollow.resume.released){moveKeys.add(e.code);e.preventDefault();return true;}
 }
 const t=controlledToken(),g=drag,wasd=g?.input==='keys';
 if(e.key==='Escape'){
  if(!g?.combat&&!rpgContext&&!wasd)return false;
  e.preventDefault();moveKeys.clear();
  if(g?.combat)endDrag(false);
  else if(wasd)endDrag(true);
  flushIdleAim();rpgContext='';controlCursor=null;dirty=true;return true;
 }
 if(!t||!tokenInputAvailable())return false;
 if(e.code==='Enter'&&wasd&&g.combat){e.preventDefault();if(!e.repeat)endDrag(true);return true;}
 if(e.key==='Shift'){
  probeLookAngle(t);
  if(!canTurnLook(t)&&!(state.vision&&visionProbe?.id===t.id&&visionProbe.angle===undefined))return false;
  e.preventDefault();
  if(!e.repeat){
   if(actionTargetPicker.request)actionTargetPicker.close();
   toggleFollowLook();
  }
  return true;
 }
 if(e.code==='KeyC'&&rpgContext===controlContext(t)&&!state.initiative?.inCombat){e.preventDefault();if(!e.repeat)toggleFollowCamera();return true;}
 if(!movementKeys.has(e.code)||g&&!wasd&&g.type!=='pan'||planPan)return false;
 e.preventDefault();
 if(g?.type==='pan')endMapPan();
 if(!drag){
  if(!beginTokenDrag(t,t.x,t.y,isEditorView(),'keys'))return true;
  controlFrame=performance.now();
  if(actionTargetPicker.request)actionTargetPicker.close();
 }
 moveKeys.add(e.code);dirty=true;return true;
}
document.addEventListener('keydown',e=>{
 if(e.defaultPrevented||e.isComposing||textControl(e.target))return;
 const controlKey=e.key==='Shift'||movementKeys.has(e.code)||e.code==='Enter'&&drag?.input==='keys'&&drag.combat||e.code==='KeyC'&&rpgContext;
 if(controlKey&&handleTokenControlKey(e)){e.stopImmediatePropagation();return;}
 if(e.key==='Enter'&&!e.repeat&&!e.ctrlKey&&!e.metaKey&&!e.altKey&&!e.shiftKey&&state?.initiative?.inCombat&&!document.querySelector('dialog[open]')&&!e.target?.closest?.('button,a,summary,input,select,textarea,[role=button]')&&!drag&&!transitionFollow&&!transitionDraft&&!mapTools.gesture&&!previewSwitchPending&&!pendingActiveSwitch){
  if(actionTargetPicker.request){if(actionTargetPicker.request.preparation){e.preventDefault();e.stopImmediatePropagation();actionTargetPicker.confirmPreparation();}return;}
  if(!state.initiative.maneuver&&!mapTools.mode&&!obstacleEditor.editing()&&mapTools.finishTurn()){e.preventDefault();e.stopImmediatePropagation();return;}
 }
 if(e.target!==canvas&&!handleObstacleOverlayKey(e)&&isEditorView()&&e.code==='KeyR'&&!document.querySelector('dialog[open]'))obstacleEditor.keydown(e);
},true);
function tickTokenControls(now,active){
 if(transitionFollow){controlFrame=now;return;}
 const elapsed=Math.max(0,(now-(controlFrame||now))/1000),dt=Math.min(.05,elapsed);controlFrame=now;
 const t=controlledToken();if(rpgContext&&(!t||rpgContext!==controlContext(t)||state.initiative?.inCombat)){rpgContext='';moveKeys.clear();}
 if(!active)return;
 if(drag?.input==='keys'){
  if(!t||t.id!==drag.id||!tokenInputAvailable()||socket?.readyState!==WebSocket.OPEN){moveKeys.clear();if(!drag.combat)endDrag(true);else if(!t||t.id!==drag.id||socket?.readyState!==WebSocket.OPEN)endDrag(false);}
  if(drag?.input==='keys'&&moveKeys.size&&!planPan&&!drag.commitWhenPreview){const direction=keyboardDirection(moveKeys);if(direction&&dt){const speed=Math.max(1,Math.min(10000,t.size*2.5));drag.pointerX=drag.x+direction.x*speed*dt;drag.pointerY=drag.y+direction.y*speed*dt;drag.pointerDirty=true;}}
 }
 processTokenDrag(now,elapsed);
 if(!drag){
  let pose;
  if(rpgContext&&followCamera&&!rpgView.paused){
   pose=queuedPose(t)||visuals.get(t.id)||t;
   updateRpgCamera(pose,elapsed);
  }
  processIdleLook(now,dt,pose);
 }
}
canvas.onpointermove=e=>{
 if(panDuringToolDrag(e))return;
 if(drag?.type==='transitionPlace'){
  if(e.pointerId===drag.pointerId)updateTransitionPlacement(e);
  return;
 }
 if(drag?.type==='tokenGroup')return moveBestiaryTokens(e);
 if(mapFrame?.id===e.pointerId){mapFrame.current=npcMapPoint(e);dirty=true;return;}
 if(drag?.type==='assetArea'){updateAssetArea(drag,npcMapPoint(e),camera.scale);dirty=true;return;}
 if(!drag&&!planPan){
  if((spacePressed||mapTools.hand)&&!npcManager.gesture&&!bestiary.work?.paint&&!obstacleEditor.selectionDrag&&!obstacleEditor.rectangleDrag&&!obstacleEditor.nodeDrag&&!obstacleEditor.eraseDrag&&!areaEditor.gesture&&!mapTools.gesture)return;
  if(bestiary.work?.paint){bestiary.work.paint.move(e);return;}
  if((npcManager.gesture||npcManager.mode)&&npcManager.move(e,npcMapPoint(e)))return;
 }
 setControlCursor(e);if(drag?.commitWhenPreview)return;
 if(transitionFollow){const g=transitionFollow.resume;if(g?.input==='move'){if(!(e.buttons&1))g.released=true;else{const p=point(e),prior=g.pendingCursor;if(prior){g.pointerX+=(p.x-prior.x)/camera.scale;g.pointerY+=(p.y-prior.y)/camera.scale;}g.pendingCursor=p;}}return;}
 if(planPan){if(e.pointerId===planPan.id){const p=point(e);camera.x=planPan.x-(p.x-planPan.at.x)/camera.scale;camera.y=planPan.y-(p.y-planPan.at.y)/camera.scale;scheduleViewportSave();dirty=true;}return;}
 if(drag?.input==='keys'){if(drag.combat&&followLook&&canTurnLook(state?.tokens?.[drag.id])&&controlCursor){drag.angle=cursorHeading(drag,cursorWorld(),camera.scale,drag.angle);drag.pointerDirty=true;}dirty=true;return;}
 if(drag?.input==='look'){if(controlCursor){drag.angle=cursorHeading(drag,cursorWorld(),camera.scale,drag.angle);drag.pointerDirty=true;dirty=true;}return;}
 if(drag?.type==='pan'){
  if(e.pointerId!==drag.pointerId)return;
  if(!(e.buttons&drag.buttonMask)){endMapPan();return;}
  if(drag.onClick){
   if(Math.hypot(e.clientX-drag.px,e.clientY-drag.py)<3)return;
   drag.onClick=null;
  }
  drag.clientX=e.clientX;drag.clientY=e.clientY;drag.pointerDirty=true;renderDiagnostics.count('camera_pan_input');return;
 }
 if(mapTools.pointerMove(e)){hideAreaInspection();return;}if(drag)hideAreaInspection();const p=point(e),wx=camera.x+p.x/camera.scale,wy=camera.y+p.y/camera.scale;if(!actionTargetPicker.request&&obstacleEditor.pointerMove(e,{x:wx,y:wy}))return;if(isEditorView()&&areaEditor.move(e,{x:wx,y:wy}))return;if(!drag&&state){updateVisionHover(wx,wy);updateObjectPointer(e,wx,wy);}else if(drag&&hoveredObject)objectPresentation.pointer(null,e.clientX,e.clientY,false);if(actionTargetPicker.request?.preparation){targetHover={x:wx,y:wy};actionTargetPicker.updatePreparation({x:wx,y:wy,floorId:currentFloorID});dirty=true;return;}if(actionTargetPicker.request){targetHover={x:wx,y:wy,token:actionTargetPicker.selector==='select(character)'?targetedTokenAt(wx,wy):null,object:actionTargetPicker.selector==='select(object)'?targetedObjectAt(wx,wy):null,door:actionTargetPicker.selector==='select(door)'?actionDoorAt(state,currentFloorID,wx,wy,camera.scale):null};dirty=true;return;}if(transitionDraft?.phase==='placingB'){transitionCursor={x:wx,y:wy};dirty=true;}if(!drag)return;if(drag.type==='assetGroup'){const dx=wx-drag.start.x,dy=wy-drag.start.y,pivot=drag.pivot,angle=drag.mode==='rotate'?(Math.atan2(wy-pivot.y,wx-pivot.x)-Math.atan2(drag.start.y-pivot.y,drag.start.x-pivot.x))*180/Math.PI:0;drag.transforms=transformGroup(drag.elements,pivot,drag.mode==='move'?dx:0,drag.mode==='move'?dy:0,angle);drag.moved=true;}else if(drag.type==='token'){drag.pointerX=wx-drag.dx;drag.pointerY=wy-drag.dy;drag.pointerDirty=true;}else if(drag.type==='element'){const transform=transformedFromDrag(drag.start,drag.mode,wx-drag.pointerX,wy-drag.pointerY,e.shiftKey);drag.transform=transform;drag.moved=true;}else if(drag.type==='transitionTransform'){if(state.transitions?.[drag.id]){drag.preview=transformTransitionEndpoint(drag.startEndpoint,drag.part,drag.start,{x:wx,y:wy});drag.moved=true;}}dirty=true;};
function endDrag(commit=true){
 if(commit&&drag?.type==='token')processTokenDrag();const completed=drag;
 if(completed?.combat){
  moveKeys.clear();if(commit&&completed.moved){
   const status=movementStatus(state,completed,characterWatch.snapshot,currentFloorID),angle=canTurnLook(state?.tokens?.[completed.id])&&headingDistance(completed.angle,completed.combat.fromAngle)>.000001?normalizeHeading(completed.angle):undefined;
   if(status.reason==='Расчёт пространственных эффектов'){completed.commitWhenPreview=performance.now();completed.movementStatus=status;requestCrossingPreview(completed,performance.now());dirty=true;return;}
   if(!status.allowed||positionOutbox?.data.queue.length||outbox?.data.queue.some(actorCommandPending)){showMovementNotice(state.tokens[completed.id],status.reason||'Дождитесь подтверждения предыдущей команды',completed);if(completed.input==='keys'){dirty=true;return;}}
   else queueCommand('combatMove',{token:{id:completed.id,floorId:completed.floorId,x:completed.x,y:completed.y},combatMove:{...completed.combat,expectedCost:status.cost},...(angle===undefined?{}:{lookAngle:angle}),ignoreObstacles:!!completed.ignoreObstacles,previewRevision:state?.previewRevision||0});
  }
  drag=null;planPan=null;dirty=true;return;
 }
 drag=null;
 if(completed?.type==='token'){
  const token=state?.tokens?.[completed.id];
  moveKeys.clear();if(completed.moved&&token&&(completed.administrativeMove||!tokenMovementError(state,token))){
   const paidInPlace=completed.administrativeMove&&completed.x===token.x&&completed.y===token.y&&paidTurn(state);
   const angle=completed.angleTouched&&!paidInPlace&&canTurnLook(token)?normalizeHeading(completed.angle):undefined;
   if(completed.turn&&angle!==undefined&&!positionOutbox?.data.queue.length){
    send({type:'move',motion:motionInput(completed,state,false,completed.turn.at),expectedTransitionRevision:completed.expectedTransitionRevision,realtimeMoveEpoch:completed.realtimeMoveEpoch,ignoreObstacles:!!completed.ignoreObstacles,token:{id:token.id,floorId:token.floorId,x:completed.networkX,y:completed.networkY},lookAngle:completed.turn.angle});
   }
   queuePosition({motion:motionInput(completed,state,true),expectedTransitionRevision:completed.expectedTransitionRevision,realtimeMoveEpoch:completed.realtimeMoveEpoch,administrativeMove:!!completed.administrativeMove,ignoreObstacles:!!completed.ignoreObstacles,token:{id:completed.id,floorId:completed.floorId,x:completed.x,y:completed.y},...(angle===undefined?{}:{lookAngle:angle})});
   // Finish the last local turn after release, using the same ordered heading stream.
   if(followLook&&angle!==undefined&&headingDistance(completed.steering.target,angle)>.15)aimSession={id:token.id,context:controlContext(token),transitionRevision:token.transitionRevision||0,start:angle,steering:{...completed.steering},network:angle,lastSent:-Infinity,sent:false};
  }
  dirty=true;return;
 }
 if(completed&&completed.type!=='pan'&&completed.type!=='assetArea'&&(completed.moved||completed.invalid||!commit)&&(completed.invalid?journal.level!=='off':journal.enabled('info'))){const meta=gestureMetadata(completed,commit||completed.type==='token'&&completed.moved,state?.scene?.id);diag(completed.invalid?'warn':'info','gesture.finished',meta);}if(completed?.type==='assetArea'){if(assetAreaTool)setAssetAreaTool(false);if(commit&&isEditorView()&&completed.floorId===currentFloorID)chooseAssets(finishAssetArea(state,currentFloorID,completed));}else if(completed?.type==='assetGroup'&&completed.moved&&commit){queueAssetBatch('elementTransform',completed.transforms.filter(e=>state.elementCatalog?.[e.id]||state.elements[e.id]).map(element=>({element})));}else if(commit&&completed?.type==='element'&&completed.moved)queueTransform('elementTransform',{element:{id:completed.id,transform:completed.transform}});else if(commit&&completed?.type==='transitionTransform'&&completed.moved){const endpoint=state?.transitions?.[completed.id]?.[completed.key];if(endpoint&&endpoint.floorId===completed.startEndpoint.floorId&&endpoint.shape===completed.startEndpoint.shape){const {position}=completed.preview;const geometry=completed.preview.shape==='rect'?{width:completed.preview.width,height:completed.preview.height,rotation:completed.preview.rotation}:{radius:completed.preview.radius};updateTransition(completed.id,{[completed.key]:{...endpoint,position,...geometry}});}else diag('warn','transition.gesture_rejected',{transition:completed.id,reason:'endpoint_changed'});}fillElementProperties();fillTransitionProperties();dirty=true;}
 canvas.onpointerleave=()=>{if(areaEditor.tool==='brush'&&!areaEditor.gesture){areaEditor.cursor=null;dirty=true;}obstacleEditor.clearMarkerHover();controlCursor=null;if(!drag)flushIdleAim();if(visionHoverID){visionHoverID='';dirty=true;}if(targetHover){targetHover=null;if(actionTargetPicker.request?.preparation)actionTargetPicker.updatePreparation(null);dirty=true;}};
canvas.addEventListener('pointerleave',()=>{
 const paint=bestiary.work?.paint;
 if(paint&&!paint.gesture){paint.cursor=null;dirty=true;}
});
canvas.onpointerup=e=>{
 if(toolPointer?.id===e.pointerId)toolPointer=null;
 if(drag?.type==='transitionPlace')return finishTransitionPlacement(e);
 if(drag?.type==='tokenGroup')return finishBestiaryTokens(e);
 if(mapFrame?.id===e.pointerId)return finishTokenFrame(e);
 if(bestiary.work?.paint?.up(e))return;
 if(npcManager.gesture&&npcManager.up(e,npcMapPoint(e)))return;
 if(transitionFollow?.resume?.input==='move'){transitionFollow.resume.released=true;return;}
 if(planPan&&e.pointerId===planPan.id){planPan=null;dirty=true;return;}if(drag?.input==='keys')return;
 if(drag?.type==='pan'){
  if(e.pointerId===drag.pointerId){
   const pick=drag.pickToken&&Math.hypot(e.clientX-drag.px,e.clientY-drag.py)<5?drag.pickToken:null;
   if(drag.onClick&&Math.hypot(e.clientX-drag.px,e.clientY-drag.py)<3){
    const click=drag.onClick;endMapPan();click();return;
   }
   drag.clientX=e.clientX;drag.clientY=e.clientY;drag.pointerDirty=true;endMapPan();
   if(pick)mapTools.combatTracker.addActor(pick);
  }
  return;
 }
 const obstaclePoint=point(e);
 if(obstacleEditor.pointerUp(e,true,{x:camera.x+obstaclePoint.x/camera.scale,y:camera.y+obstaclePoint.y/camera.scale}))return;
 if(areaEditor.gesture){areaEditor.move(e,{x:camera.x+obstaclePoint.x/camera.scale,y:camera.y+obstaclePoint.y/camera.scale});if(areaEditor.up(true))return;}if(mapTools.pointerUp(e,true))return;if(drag?.combat&&drag.input!=='look'&&e){const p=point(e);drag.pointerX=camera.x+p.x/camera.scale-drag.dx;drag.pointerY=camera.y+p.y/camera.scale-drag.dy;drag.pointerDirty=true;}if(drag?.type==='element'&&drag.moved){const p=point(e);drag.transform=transformedFromDrag(drag.start,drag.mode,camera.x+p.x/camera.scale-drag.pointerX,camera.y+p.y/camera.scale-drag.pointerY,e.shiftKey);}if(drag?.type==='transitionTransform'){const p=point(e),at={x:camera.x+p.x/camera.scale,y:camera.y+p.y/camera.scale};if(drag.moved||Math.hypot(at.x-drag.start.x,at.y-drag.start.y)*camera.scale>1){drag.preview=transformTransitionEndpoint(drag.startEndpoint,drag.part,drag.start,at);drag.moved=true;}}if(drag?.type==='assetArea'&&e){const p=point(e);updateAssetArea(drag,{x:camera.x+p.x/camera.scale,y:camera.y+p.y/camera.scale},camera.scale);}endDrag(true);};
canvas.onpointercancel=canvas.onlostpointercapture=e=>{
 if(toolPointer?.id===e.pointerId)toolPointer=null;
 if(drag?.type==='tokenGroup'||drag?.type==='transitionPlace'){
  if(drag.pointerId===e.pointerId){drag=null;dirty=true;}
  return;
 }
 if(mapFrame?.id===e.pointerId){mapFrame=null;dirty=true;return;}
 if(bestiary.work?.paint?.up(e))return;
 if(npcManager.up(e,null))return;
 if(transitionFollow?.resume?.input==='move'){transitionFollow.resume.released=true;return;}
 if(planPan&&e.pointerId===planPan.id){planPan=null;return;}if(drag?.input==='keys')return;
 if(drag?.type==='pan'){
  if(e.pointerId===drag.pointerId)endMapPan();
 }else if(!obstacleEditor.pointerUp(e,false)&&!areaEditor.up(false)&&!mapTools.pointerUp(e,false)&&drag)endDrag(false);
};
canvas.onauxclick=e=>{if(e.button===1)e.preventDefault();};
canvas.oncontextmenu=e=>{
 e.preventDefault();
 if(bestiary.work?.paint)return;
 if(actionTargetPicker.request){actionTargetPicker.close();return;}
 if(!state||npcManager.mode||drag?.type==='pan'||mapTools.mode==='pen'||areaEditor.tool||obstacleEditor.editing())return;
 const p=point(e),wx=camera.x+p.x/camera.scale,wy=camera.y+p.y/camera.scale,gm=isEditorView();
 const token=targetedTokenAt(wx,wy);
 if(gm&&token&&canMove(token)){openTokenContextMenu(token.id,e.clientX,e.clientY);return;}
 closeTokenContextMenu();
 const door=actionDoorAt(state,currentFloorID,wx,wy,camera.scale);
 if(door){sceneTree.menu(doorActionMenuItems(door),e.clientX,e.clientY);return;}
 if(gm){
  const hit=transitionHit(state,currentFloorID,wx,wy,camera.scale,selectedTransition,selectedTransitionKey);
  if(hit&&hit.part!=='navigate'){
   if(sceneUI.role!=='build'||editorPanel()==='transitions')selectTransition(hit.transition.id,hit.key);
   sceneTree.showTransitionMenu(hit.transition.id,e.clientX,e.clientY,hit.key);
   return;
  }
  const element=elementsAtPoint(state,currentFloorID,wx,wy,sceneRenderIndex).find(item=>{
   const alpha=elementAlphaAt(item,wx,wy);
   return alpha===null||alpha>0;
  });
  if(element){sceneTree.showElementMenu(element.id,e.clientX,e.clientY);return;}
 }
 const object=targetedObjectAt(wx,wy);
 if(object&&!object.loading){
  if(gm)sceneTree.showElementMenu(object.id,e.clientX,e.clientY);
  else sceneTree.menu(objectActionMenuItems(object),e.clientX,e.clientY);
 }else sceneTree.closeMenu();
};
canvas.onkeydown=e=>{
 if(e.defaultPrevented||handleObstacleOverlayKey(e))return;
 if(!actionTargetPicker.request&&(obstacleEditor.keydown(e)||areaEditor.keydown(e)))return;
 if(isEditorView()&&!bestiary.opened){
  if(assetShortcut(e)==='copy'&&copyAssets()){mediaLibrary.clearClipboard();e.preventDefault();return;}
  if((e.ctrlKey||e.metaKey)&&e.code==='KeyD'&&selectedElement&&copyAssets()){e.preventDefault();pasteAssets();return;}
  if(e.key==='Delete'){
   if(selected)$('delete').click();
   else if(selectedElement)$('deleteElement').click();
   else if(selectedTransition)$('deleteTransition').click();
  }
 }
 if(e.code==='KeyF'&&!e.ctrlKey&&!e.metaKey&&!e.altKey)fit();
};
$('continuous').onchange=()=>{dirty=true;};$('reconnect').onclick=()=>socket?.close();
$('stress').onclick=()=>{if(!state)return;for(let i=0;i<100;i++)addToken('',camera.x+(i%10)*100,camera.y+Math.floor(i/10)*100);toast('Добавлено 100 тестовых токенов');};
$('clearCache').onclick=async()=>{await cacheQueue;const db=await dbPromise;if(db){await new Promise(resolve=>{const tx=db.transaction('assets','readwrite');tx.objectStore('assets').clear();tx.oncomplete=tx.onerror=tx.onabort=resolve;});}diskBytes=0;diskEnabled=!!db;diskTouches.clear();nativeSizes.clear();for(const entry of memory.values()){entry.bitmap.close();entry.fallback?.bitmap.close();}memory.clear();memoryBytes=0;artwork.clear();clearPortraits();dirty=true;toast('Кэш очищен. Сцена сохранена.');};

let decodeEdge=512, imagePlans=new Map(),fallbackWanted=new Set(),lodFallbacks=0,imageDegradations=0;const nativeSizes=new LimitedMap(METADATA_CACHE_LIMIT);
function cacheKey(path){return `${credentials.session}/${path}`;}
function nativeSize(path){
 const key=cacheKey(path);if(nativeSizes.has(key))return nativeSizes.get(key);
 const [asset,file]=path.split('/'),a=state?.assets[asset]??maneuverSight.assets?.[asset]??npcPlayback.assets[asset];let width=512,height=512;
 if(file==='token.png'&&a){width=a.width;height=a.height;if(a.representationVersion==='raster-v3-shared-png-tile512'){const scale=Math.min(1,512/Math.max(width,height));width=Math.round(width*scale);height=Math.round(height*scale);}else{while(width>512||height>512){width=Math.ceil(width/2);height=Math.ceil(height/2);}}}
 else if(file==='image.png'&&a){width=a.width;height=a.height;}
 else if(a){const match=file.match(/^(\d+)_(\d+)_(\d+)\.png$/);if(match){const [,z,x,y]=match.map(Number);width=Math.min(512,Math.ceil(a.width/2**z)-x*512);height=Math.min(512,Math.ceil(a.height/2**z)-y*512);}}
 return {width:Math.max(1,width),height:Math.max(1,height)};
}
function requestImage(path,screenEdge,priority='visible'){
 const key=cacheKey(path),native=nativeSize(path);
 if(screenEdge===undefined){const z=Number(path.split('/')[1].split('_')[0]);screenEdge=Math.max(native.width,native.height)*2**z*camera.scale*(canvas.width/viewport.w);}
 const entry=memory.get(key),currentEdge=entry?Math.max(entry.bitmap.width,entry.bitmap.height):0,size=decodedSize(native.width,native.height,screenEdge,currentEdge),old=imagePlans.get(key),rank=priority==='prefetch'?1:0;
 if(!old)imagePlans.set(key,{...size,native,priority:rank});
 else if(rank<old.priority){old.priority=rank;old.width=size.width;old.height=size.height;}
 else if(rank===old.priority&&(size.width>old.width||size.height>old.height)){old.width=size.width;old.height=size.height;}
 if(entry&&rank===0){entry.used=performance.now();memory.delete(key);memory.set(key,entry);}
 return entry?.bitmap;
}
function peekImage(path){const key=cacheKey(path),entry=memory.get(key);if(!entry)return null;entry.used=performance.now();memory.delete(key);memory.set(key,entry);fallbackWanted.add(key);lodFallbacks++;return entry.bitmap;}
function releaseImage(key){const e=memory.get(key);if(e){e.bitmap.close();e.fallback?.bitmap.close();memoryBytes-=e.size;memory.delete(key);}}
function degradeImage(key){const e=memory.get(key);if(!e?.fallback)return;const fallback=e.fallback;e.bitmap.close();memoryBytes-=e.size-fallback.size;memory.set(key,{bitmap:fallback.bitmap,bitmapSize:fallback.size,size:fallback.size,used:e.used});imageDegradations++;}
function dropImageFallback(key){const e=memory.get(key);if(!e?.fallback)return;e.fallback.bitmap.close();memoryBytes-=e.fallback.size;e.size=e.bitmapSize;delete e.fallback;}
function evictImages(projectedBytes=memoryBytes){const plan=planLRUEviction(memory,wanted,projectedBytes,assetLimit);for(const key of plan.degradeKeys)degradeImage(key);for(const key of plan.keys)releaseImage(key);return plan.remaining;}
function trimImages(){evictImages();}
const imageBytes=p=>p.width*p.height*4;
function imageNeedsDecode(entry,plan){return !entry||entry.bitmap.width!==plan.width||entry.bitmap.height!==plan.height;}
function scheduleImages(){
 const visible=[],prefetch=[];for(const [key,plan]of imagePlans)(plan.priority===0?visible:prefetch).push({key,plan});
 let fallbackBytes=0;for(const key of fallbackWanted)fallbackBytes+=memory.get(key)?.size||0;
 const visibleBytes=fitPlansToBudget(visible,Math.max(0,assetLimit-fallbackBytes)),admitted=new Map();for(const item of visible)admitted.set(item.key,item.plan);
 let prefetchBudget=Math.min(Math.max(0,assetLimit-fallbackBytes-visibleBytes),Math.floor(assetLimit*.20));
 // Reuse already-decoded neighbours first, then admit cheap new prefetches.
 prefetch.sort((a,b)=>(memory.has(b.key)?1:0)-(memory.has(a.key)?1:0)||imageBytes(a.plan)-imageBytes(b.plan));
 for(const {key,plan}of prefetch){const bytes=imageBytes(plan);if(bytes<=prefetchBudget){admitted.set(key,plan);prefetchBudget-=bytes;}}
 wanted=new Set([...admitted.keys(),...fallbackWanted]);decodeEdge=0;for(const p of admitted.values())decodeEdge=Math.max(decodeEdge,p.width,p.height);
 for(const key of failures.keys())if(!wanted.has(key))failures.delete(key);
 // Size changes no longer abort in-flight work. Camera motion can change a plan
 // every frame; finishing a slightly stale decode is cheaper than restarting it.
 abortUnwantedImageLoads(pending,wanted);
 let forecast=memoryBytes;
 for(const [key,p]of admitted){const e=memory.get(key),c=pending.get(key);if(!imageNeedsDecode(e,p))continue;const target=c?c.width*c.height*4:imageBytes(p);forecast+=Math.max(0,target-(e?.bitmapSize||0));}
 if(forecast>assetLimit)for(const key of admitted.keys()){const fallbackSize=memory.get(key)?.fallback?.size||0;if(!fallbackSize)continue;dropImageFallback(key);forecast-=fallbackSize;if(forecast<=assetLimit)break;}
 evictImages(forecast);
 trimImages();
 const ordered=[...admitted].sort((a,b)=>a[1].priority-b[1].priority);
 for(const [key,p]of ordered){if(activeLoads>=6)break;const entry=memory.get(key);if((p.priority>0&&entry)||!imageNeedsDecode(entry,p)||pending.has(key)||(failures.get(key)||0)>Date.now())continue;loadImage(key,p);}
}
function installImage(key,bitmap){
 const size=bitmap.width*bitmap.height*4,old=memory.get(key);
 evictImages(memoryBytes+Math.max(0,size-(old?.bitmapSize||0)));const baseBytes=memoryBytes-(old?.size||0)+size;if(baseBytes>assetLimit&&(!old||baseBytes>=memoryBytes)){bitmap.close();return false;}
 const candidates=[];if(old?.bitmapSize<size)candidates.push({bitmap:old.bitmap,size:old.bitmapSize});if(old?.fallback?.size<size)candidates.push(old.fallback);candidates.sort((a,b)=>b.size-a.size);
 const fallback=candidates.find(candidate=>memoryBytes-(old?.size||0)+size+candidate.size<=Math.floor(assetLimit*.85))||null;
 if(old){if(old.bitmap!==fallback?.bitmap)old.bitmap.close();if(old.fallback?.bitmap!==fallback?.bitmap)old.fallback?.bitmap.close();memoryBytes-=old.size;}
 const entry={bitmap,bitmapSize:size,size:size+(fallback?.size||0),used:performance.now()};if(fallback)entry.fallback=fallback;memory.set(key,entry);memoryBytes+=entry.size;return true;
}
function loadImage(key,plan){
 const controller=new AbortController();controller.width=plan.width;controller.height=plan.height;pending.set(key,controller);activeLoads++;let stage='cache';
 (async()=>{
  let blob=await diskGet(key);if(controller.signal.aborted)return;
  if(blob)cacheHits++;else{stage='fetch';const path=key.slice(credentials.session.length+1),scene=state?.scene?.id;if(!scene)throw new DOMException('Scene changed','AbortError');const query=new URLSearchParams({session:credentials.session,scene,activeTokenId:state?.activeTokenId||'',previewKey:state?.playerPreview?state.previewAssetKey||'':'',visionKey:state?.visionAssetKey||''});if(isEditorView()&&objectEditor.hasPendingAsset(path.split('/')[0]))query.set('objectEditor','1');const res=await diagnosticFetch(`/api/asset/${path}?${query}`,{headers:campaignHeaders(),signal:controller.signal,cache:diskEnabled?'no-store':'force-cache'});if(!res.ok)throw new Error(`Изображение: HTTP ${res.status}`);blob=await res.blob();tileBytes+=blob.size;diskPut(key,blob);}
  if(controller.signal.aborted)return;
  // Prepared resources are PNG: inspect IHDR before decode, including assets
  // newly revealed to a player whose snapshot did not yet contain metadata.
  stage='header';const header=new DataView(await blob.slice(0,24).arrayBuffer());
  if(header.byteLength<24||header.getUint32(0)!==0x89504e47)throw new Error('Некорректный PNG');
  const width=header.getUint32(16),height=header.getUint32(20);nativeSizes.set(key,{width,height});
  const sizePlan=fitImageSize(width,height,Math.max(plan.width,plan.height)),decodeStart=performance.now();
  stage='decode';const bitmap=await createImageBitmap(blob,{resizeWidth:sizePlan.width,resizeHeight:sizePlan.height,resizeQuality:'high'});const elapsed=performance.now()-decodeStart;decodeCount++;decodeMs+=elapsed;
  if(key.endsWith('/token.png'))renderDiagnostics.sample('token_decode_ms',elapsed);
  if(controller.signal.aborted||!wanted.has(key)){bitmap.close();return;}
  if(installImage(key,bitmap))failures.delete(key);
 })().catch(e=>{if(e.name!=='AbortError'&&!controller.signal.aborted){diag('warn','asset.load_failed',{...failureMetadata(e),stage,asset:key.split('/')[1]});failures.set(key,Date.now()+5000);if(failures.size===1)toast('Не удалось загрузить изображения. Повтор через 5 секунд.');}}).finally(()=>{pending.delete(key);activeLoads--;dirty=true;});
}
const activeTurnArrow=document.createElement('div');
activeTurnArrow.className='combat-turn-arrow';activeTurnArrow.hidden=true;
activeTurnArrow.setAttribute('aria-hidden','true');$('stage').append(activeTurnArrow);
function renderActiveTurnArrow(gm){
 const turn=state?.initiative;
 let arrow=null;
 const stopped=turn?.maneuver?.tokenId;
 if(turn?.inCombat&&(stopped||turn.turnIndicator==='arrow'&&turn.active)){
  const token=displayedToken(navigationToken(stopped||turn.active)||(!stopped?turn.activePosition:null));
  if(token&&token.floorId===currentFloorID){
   arrow=turnArrowGeometry(camera,viewport,token);
   const floor=state.floors?.[currentFloorID];
   const concealed=hiddenByVision(token.x,token.y)||!gm&&floor?.renderBounds&&!renderBoundsResources.intersectsCircle(state,floor,token.x,token.y,token.size/2);
   if(concealed){
    arrow=null;
   }else if(stopped&&!arrow){
    const x=(token.x-camera.x)*camera.scale,y=(token.y-camera.y)*camera.scale;
    ctx.save();ctx.beginPath();ctx.setLineDash([4,3]);ctx.lineWidth=2;ctx.strokeStyle=paint.accent;
    ctx.arc(x,y,token.size*camera.scale/2+6,0,Math.PI*2);ctx.stroke();ctx.restore();
   }
  }
 }
 const hidden=!arrow;
 if(activeTurnArrow.hidden!==hidden)activeTurnArrow.hidden=hidden;
 if(arrow)activeTurnArrow.style.transform=`translate(${arrow.x}px,${arrow.y}px) rotate(${arrow.angle}rad)`;
}
function drawOwnedVisionToken(ctx,t,at,dpr,reaction){
 const r=t.size/2;
 const edge=t.size*camera.scale*dpr;
 const bitmap=t.asset?requestImage(`${t.asset}/token.png`,edge):null;
 const portrait=!t.asset&&tokenPortrait(t,edge);
 if(reaction){
  const spec=portrait||artworkSpec(t,bitmap,edge);
  ctx.save();ctx.globalAlpha=t.opacity??1;
  drawAnimatedReaction(ctx,reaction,at.x,at.y,t.size,spec,spec.canvas||artwork.get(spec.key,spec.w,spec.h,spec.paint),camera.scale);
  ctx.restore();dirty=true;
 }else{
  ctx.save();ctx.beginPath();ctx.arc(at.x,at.y,r,0,Math.PI*2);ctx.clip();ctx.fillStyle=t.color||paint.accent;ctx.fillRect(at.x-r,at.y-r,t.size,t.size);
  if(bitmap||portrait){
   ctx.translate(at.x,at.y);ctx.rotate((t.rotation||0)*Math.PI/180);
   if(portrait)ctx.drawImage(portrait.canvas,portrait.pad,portrait.pad,portrait.d,portrait.d,-r,-r,t.size,t.size);
   else ctx.drawImage(bitmap,-r,-r,t.size,t.size);
  }
  else{ctx.fillStyle=t.color?paint.swatchInk:paint.on;ctx.textAlign='center';ctx.textBaseline='middle';ctx.font=`${14/camera.scale}px system-ui`;ctx.fillText(t.name?.[0]||'◆',at.x,at.y);}
  ctx.restore();ctx.beginPath();ctx.arc(at.x,at.y,r+2/camera.scale,0,Math.PI*2);ctx.strokeStyle=t.id===selected?paint.accent:paint.muted;ctx.lineWidth=2/camera.scale;ctx.stroke();
 }
 const p=controlCursor&&cursorWorld(),hovered=!!p&&(p.x-at.x)**2+(p.y-at.y)**2<=r*r;
 drawHeadingWedge(ctx,at.x,at.y,r+2/camera.scale,at.heading??at.angle??t.lookAngle,hovered,t.opacity??1,1/camera.scale);
}
function drawOwnedVisionTokens(ctx,dpr,displayVision,skipId,emotes){
 if(displayVision.mode==='full')return;
 ctx.save();
 for(const id of Object.keys(state.ownedTokens||{})){
  if(id===skipId)continue;
  const t=state.tokens[id];if(!t||t.floorId!==currentFloorID)continue;
  const at=drag?.type==='token'&&!drag.combat&&drag.id===t.id?drag:visuals.get(t.id)||t,r=t.size/2;
  if(!pointInRenderBounds(state,currentFloorID,at.x,at.y)||visionContains(displayVision,currentFloorID,at.x,at.y))continue;
  if(at.x+r<camera.x||at.y+r<camera.y||at.x-r>camera.x+viewport.w/camera.scale||at.y-r>camera.y+viewport.h/camera.scale)continue;
  drawOwnedVisionToken(ctx,t,at,dpr,emotes?.get(id));
 }
 ctx.restore();
}

function draw(now){
 dirty=false;
 // Keep the last complete frame while the exit floor or region is loading.
 if(transitionFollow){ensureSceneRegion(transitionFollow.view);return;}
 // Changing either dimension clears the bitmap. Only do it in the draw
 // that replaces the map and its vision mask together, before paint.
 if(canvas.width!==viewport.pixelWidth)canvas.width=viewport.pixelWidth;
 if(canvas.height!==viewport.pixelHeight)canvas.height=viewport.pixelHeight;
 const emotes=tokenEmotes.active.size?tokenEmotes.advance(state?.tokens||{},currentFloorID,now):null;
 tokenEffectBadges.length=0;imagePlans=new Map();fallbackWanted=new Set();const dpr=canvas.width/viewport.w;ctx.setTransform(dpr,0,0,dpr,0,0);ctx.fillStyle=MAP_BACKGROUND;ctx.fillRect(0,0,viewport.w,viewport.h);ctx.save();ctx.scale(camera.scale,camera.scale);ctx.translate(-camera.x,-camera.y);const right=camera.x+viewport.w/camera.scale,bottom=camera.y+viewport.h/camera.scale;ensureSceneRegion({left:camera.x,top:camera.y,right,bottom});let tokenAnimating=false,gm=false;
 beginPortraitFrame();
 const sight=maneuverSight.active?maneuverSight.frame(now,sightContext(),confirmedCombatMoves):null;
 if(sight){
  dirty=true;
  for(const [asset,size] of sight.artwork)requestImage(`${asset}/token.png`,size*camera.scale*dpr,'prefetch');
 }
 const maskOptions=renderDiagnostics.maskOptions(),controlled=controlledToken(),npcStarted=npcManager.report.active?performance.now():0,npc=npcPlayback.frame(now,drag?.npcGrab?drag.id:undefined);
 if(npcStarted)npcManager.report.playbackMS+=performance.now()-npcStarted;
 const confirmedPose=sight&&Number.isFinite(sight.passage.fromAngle)&&state.vision?.predictionEyes?.some(e=>e.id===sight.report.mover)?
  {...confirmedCombatPose(sight.passage,now),id:sight.report.mover,floorId:currentFloorID,confirmed:true}:confirmedVisionPose(now);
 const pose=state?.vision?predictionPose(now,confirmedPose):null;
 const displayVision=state?.vision&&(maneuverSight.mask(state.vision)??visionPredictor.render(state.vision,pose,{context:predictionContext(),editor:isEditorView(),enabled:!!confirmedPose||renderDiagnostics.predictionEnabled(),connected:socket?.readyState===WebSocket.OPEN,now,diagnostics:renderDiagnostics}));
 const fog=state?.vision?.fog?fogOfWar:null;
 if(fog){
  const playing=!!confirmedPose&&!confirmedPose.done;
  fog.frame(playing?displayVision:state.vision,playing,now,displayVision,{
   scale:camera.scale,x:pose?.x??controlled?.x,y:pose?.y??controlled?.y,diagnostics:renderDiagnostics.recording
  });
 }
 const npcVisible=(token,at)=>{
  const r=state.region,half=token.size/2;
  return !!r&&at.x+half>=r.left&&at.x-half<=r.right&&at.y+half>=r.top&&at.y-half<=r.bottom&&
   (token.id===state.activeTokenId||visionContains(displayVision,token.floorId,at.x,at.y));
 };
 const headingWedges=maskOptions.mode!=='off'&&state?.vision&&state.vision.mode!=='full'?[]:null;
 const foregroundId=maskOptions.mode!=='off'&&state?.vision?.mode!=='full'&&state?.vision?.floorId===currentFloorID&&controlled&&state.vision.predictionEyes?.some(e=>e.id===controlled.id&&e.angle<360)?controlled.id:null;
 let foregroundPaint=null;
 const deferForeground=foregroundId?(token,at,bounds,paint)=>{
  if(token.id!==foregroundId||token.floorId!==currentFloorID||!pointInRenderBounds(state,currentFloorID,at.x,at.y))return false;
  foregroundPaint={id:token.id,bounds:bounds(),paint};return true;
 }:undefined;
 const objectMaskRevision=objectMasks.revision;
 actionImpacts.update(now);
 if(state){const floor=state.floors?.[currentFloorID],bounds=renderBoundsAABB(floor),selectedSceneElement=state.elements?.[selectedElement];gm=isEditorView();ctx.save();ctx.fillStyle=paint.map;if(floor?.renderBounds){clipFloorRenderBounds(ctx,state,floor,renderBoundsPaths);if(bounds)ctx.fillRect(bounds.left,bounds.top,bounds.width,bounds.height);}else ctx.fillRect(camera.x,camera.y,right-camera.x,bottom-camera.y);ctx.restore();const stackStarted=performance.now();drawSceneStack({ctx,state,fog,elementTransforms:gm?elementPreviewTransforms(state.scene.id,positionOutbox?.data.queue,drag):null,currentFloorId:currentFloorID,view:{left:camera.x,top:camera.y,right,bottom},camera,dpr,requestImage,peekImage,selectedElement:selectedAssets.size>1?null:selectedElement,editor:gm,elementRevealAlpha:!gm&&entityReveals.elements.size?id=>entityReveals.alpha('elements',id,now):undefined,publicPrefetchView:hybridPlayerVision()?scenePrefetchRegion({left:camera.x,top:camera.y,right,bottom},MAX_REGION_SPAN,true):null,renderIndex:sceneRenderIndex,renderBoundsPaths,resourceBounds:renderBoundsResources,showRotationHandle:elementRotationAllowed(selectedSceneElement),drawObjectOutline:(element,asset)=>{if(asset)objectMasks.draw(ctx,element,asset,camera,requestImage,state.objectGlow,hoveredObject);return element.id===hoveredObject;},drawTokenLayer:(floorId,alpha)=>{const tokenFloor=state.floors?.[floorId],resourceVisible=!gm&&tokenFloor?.renderBounds?(x,y,radius)=>renderBoundsResources.intersectsCircle(state,tokenFloor,x,y,radius):null;const outOfBounds=gm?(x,y)=>!pointInPlayableArea(state,floorId,x,y):null;tokenAnimating=drawTokens({ctx,impactOffsets:actionImpacts.offsets.size?actionImpacts.offsets:null,sight:floorId===currentFloorID?sight:null,npc,npcVisible,npcDrawn:npcPlayback.drawn,camera,viewport,dpr,tokens:state.tokens,index:tokenIndex,visuals,moving:movingTokens,confirmedCombatMoves,correct:safeCorrection,now,drag:drag?.combat?null:drag,aim:aimSession,hover:controlCursor,selected:bestiary.opened?null:selected,selectedCharacterId:bestiary.opened?null:navigationToken(selected)?.characterInstanceId,wardrobe:gm&&!bestiary.work?.background?bestiary.work?.looks:null,markedTokens:framedTokens||bestiary.markedTokens,markedCharacters:gm?bestiary.marked:null,hoveredCharacterId:gm?bestiary.highlight:null,queue:[...(outbox?.data.queue||[]),...(positionOutbox?.data.queue||[])],requestImage,artwork,delta:now-lastFrame,floorId,alpha,revealAlpha:!gm&&entityReveals.tokens.size?id=>entityReveals.alpha('tokens',id,now):undefined,outOfBounds,resourceVisible,characterDisplays:state.characterDisplays,resourceOverlays:state.resourceOverlays,resourceOverlayDefinitions:state.resourceOverlayDefinitions,movementSettings:settingsOf(state),initiative:state.initiative,combatPicks:mapTools.combatTracker.picking?mapTools.combatTracker.roster:null,showCharacterIDs:characterIDsEnabled(),effectMode:tokenEffectMode,effectBadges:tokenEffectBadges,foregroundTokenId:foregroundId,deferForeground,emotes,headingWedges:floorId===currentFloorID?headingWedges:null})||tokenAnimating;if(floorId!==currentFloorID)actionImpacts.draw({ctx,camera,viewport,dpr,tokens:state.tokens,visuals,floorId,alpha,resourceVisible,now});}});renderDiagnostics.sample('scene_stack_cpu_ms',performance.now()-stackStarted);}
 const gridView=mapTools.gridPresentation(grid);if(grid&&grid.key!==gridView.key)grid=null;$('grid').classList.toggle('active',gridView.visible);if(gridView.visible){const {step,x:originX,y:originY}=gridSpec(gridView.settings);const screenStep=step*camera.scale;if(screenStep>=12){ctx.save();const floor=state?.floors?.[currentFloorID];if(!gm&&floor?.renderBounds)clipFloorRenderBounds(ctx,state,floor,renderBoundsPaths);ctx.strokeStyle=gridView.preview?paint.accent+'65':paint.mapline+'47';ctx.lineWidth=1/camera.scale;ctx.beginPath();for(let x=originX+Math.floor((camera.x-originX)/step)*step;x<right;x+=step){ctx.moveTo(x,camera.y);ctx.lineTo(x,bottom);}for(let y=originY+Math.floor((camera.y-originY)/step)*step;y<bottom;y+=step){ctx.moveTo(camera.x,y);ctx.lineTo(right,y);}ctx.stroke();ctx.restore();}}
 if(gm){const group=selectedAssetElements();if(drag?.type==='assetGroup'&&drag.transforms){const transforms=new Map(drag.transforms.map(e=>[e.id,e.transform]));for(let i=0;i<group.length;i++)if(transforms.has(group[i].id))group[i]={...group[i],transform:transforms.get(group[i].id)};}if(group.length>1){const b=groupBounds(group);ctx.save();ctx.strokeStyle=paint.accent;ctx.fillStyle=paint.accent;ctx.lineWidth=2/camera.scale;ctx.strokeRect(b.left,b.top,b.right-b.left,b.bottom-b.top);ctx.setLineDash([4/camera.scale,4/camera.scale]);for(const e of group){const t=e.transform;ctx.save();ctx.translate(t.x+t.width/2,t.y+t.height/2);ctx.rotate(t.rotation*Math.PI/180);ctx.strokeRect(-t.width/2,-t.height/2,t.width,t.height);ctx.restore();}ctx.setLineDash([]);ctx.beginPath();ctx.moveTo(b.x,b.top);ctx.lineTo(b.x,b.top-28/camera.scale);ctx.stroke();ctx.beginPath();ctx.arc(b.x,b.top-28/camera.scale,5/camera.scale,0,Math.PI*2);ctx.fill();ctx.restore();}if(drag?.type==='assetArea'&&drag.moved){const a=drag.start,b=drag.current;ctx.save();ctx.strokeStyle=defaultTokenColor;ctx.fillStyle=paint.accent+'22';ctx.lineWidth=1/camera.scale;ctx.fillRect(a.x,a.y,b.x-a.x,b.y-a.y);ctx.strokeRect(a.x,a.y,b.x-a.x,b.y-a.y);ctx.restore();}}
 guideAreaLabels.length=0;
 let previewConeDrawn=false;
 if(fog){ctx.save();fog.clipLive(ctx);}
 if(mapTools.showCones&&state?.visionCones&&mapTools.conesAllowed()&&displayVision?.floorId===currentFloorID){
  ctx.save();
  const floor=state.floors?.[currentFloorID];
  if(floor?.renderBounds)clipFloorRenderBounds(ctx,state,floor,renderBoundsPaths);
  previewConeDrawn=drawVisionCones(ctx,{view:state.visionCones,vision:displayVision,gm,selected,tokens:state.tokens,visuals,sight,npc,drag,camera,right,bottom,isPlayerToken});
  ctx.restore();
 }
 if(state&&(state.areas?.length||areaBursts.active)){ctx.save();if(!gm&&state.floors?.[currentFloorID]?.renderBounds)clipFloorRenderBounds(ctx,state,state.floors[currentFloorID],renderBoundsPaths);drawSceneAreas(ctx,state,camera,currentFloorID,{left:camera.x,top:camera.y,right,bottom},guideAreaLabels,visuals,gm);areaBursts.draw(ctx,state,camera,currentFloorID,{left:camera.x,top:camera.y,right,bottom},now);ctx.restore();}

 if(state&&!obstacleEditor.active&&!(gm&&obstacleEditor.showWalls))drawActionDoors(ctx,state,currentFloorID,camera.scale,{left:camera.x,top:camera.y,right,bottom});
 if(fog)ctx.restore();
 let wallVision=null;
 if(state?.vision){
  wallVision=displayVision;
  const maskStarted=performance.now();
  const maskResult=visionMask.draw(ctx,displayVision,camera,viewport.w,viewport.h,dpr,{...maskOptions,fog,lowMemory:memoryLimit<=64*MIB,floorId:currentFloorID,now,softEdges:visionVisual.softEdges,smoothReveal:visionVisual.revealMs>0,revealMs:visionVisual.revealMs,effectContext:predictionContext()+visionPresentationContext(state.vision)});
  const maskMs=performance.now()-maskStarted;renderDiagnostics.maskResult(maskResult,maskMs);if(maskResult.polishPixels){renderDiagnostics.sample('mask_polish_cpu_ms',maskResult.polishMs);renderDiagnostics.sample('mask_polish_pixels',maskResult.polishPixels);}if(maskResult.polishActive)renderDiagnostics.count('mask_reveal_frames');if(maskResult.polishBypassed)renderDiagnostics.count('mask_polish_bypassed');
  fog?.reportPreparation(renderDiagnostics);
  if(displayVision.predictedPose&&maskResult.status==='rebuild')visionPredictor.noteMaskCost(maskMs);
  if(visionPredictor.pending)dirty=true;
  const eyeIndex=pose?state.vision.predictionEyes?.findIndex(e=>e.id===pose.id):-1;
  const localUnrestricted=!!(displayVision.predictedPose&&!displayVision.predictionClips);
  const localPublic=localUnrestricted&&!!state.vision.predictionGeometryPublic;
  renderDiagnostics.setPredictionCoverage(eyeIndex>=0?{outside:!polygonContains(state.vision.masks?.[eyeIndex],pose),public:localPublic,unrestricted:localUnrestricted}:null);
  if(localPublic)renderDiagnostics.count('prediction_public_draws');
  const observerID=pose?.id||(drag?.type==='token'||drag?.type==='vision'?drag.id:gm?selected:state.activeTokenId);
  if(renderDiagnostics.recording){
   const eye=state.vision.predictionEyes?.find(e=>e.id===observerID),predicted=displayVision.predictedPose;
   if(eye&&eye.angle<360)renderDiagnostics.headingFrame(`${predictionContext()}/${observerID}`,{requested:pose?.heading,authority:eye.heading,token:state.tokens[observerID]?.lookAngle,displayed:predicted?.id===observerID?predicted.heading:eye.heading,source:predicted?.id===observerID?(displayVision.predictionClips?'restricted':'local'):'server',aim:aimSession?.id===observerID});else renderDiagnostics.headingFrame(null);
  }
  const center=state.vision.floorId===currentFloorID&&state.vision.observerCenters?.[observerID],position=visuals.get(observerID);
  if(center&&position){
   renderDiagnostics.sample('fov_offset_css_px',Math.hypot(position.x-center.x,position.y-center.y)*camera.scale);
   const predicted=displayVision.predictedPose,displayed=predicted?.id===observerID?predicted:center;
   if(pose?.id===observerID){
    renderDiagnostics.sample('fov_display_offset_css_px',Math.hypot(position.x-displayed.x,position.y-displayed.y)*camera.scale);
    const confirmed=state.vision.predictionEyes?.find(e=>e.id===observerID);
    if(confirmed&&confirmed.angle<360)renderDiagnostics.sample('fov_display_angle_error_deg',headingDistance(pose.heading,predicted?.id===observerID?predicted.heading:confirmed.heading));
    if(!predicted&&(Math.hypot(pose.x-center.x,pose.y-center.y)>.1||confirmed&&confirmed.angle<360&&headingDistance(pose.heading,confirmed.heading)>.01))renderDiagnostics.count('prediction_unmatched_draws');
   }
   if(predicted?.id===observerID){renderDiagnostics.count('prediction_draws');renderDiagnostics.sample('prediction_visual_offset_css_px',Math.hypot(position.x-predicted.x,position.y-predicted.y)*camera.scale);renderDiagnostics.sample('prediction_authoritative_offset_css_px',Math.hypot(predicted.x-center.x,predicted.y-center.y)*camera.scale);const eye=state.vision.predictionEyes?.find(e=>e.id===observerID);if(eye)renderDiagnostics.sample('prediction_authoritative_angle_deg',headingDistance(predicted.heading,eye.heading));}
   if(drag?.type==='token'&&drag.id===observerID&&renderDiagnostics.lastProjection!==null)renderDiagnostics.sample('fov_age_during_drag_ms',performance.now()-renderDiagnostics.lastProjection);
  }
  if(!gm&&!state.vision.hideOutsideVision)drawOwnedVisionTokens(ctx,dpr,displayVision,foregroundPaint?.id,emotes);
  if(foregroundPaint){
   if(visionMask.overlay)visionMask.drawForegroundRect(viewport.w,viewport.h,dpr,foregroundPaint.bounds,foregroundPaint.paint);
   else{ctx.save();ctx.setTransform(dpr,0,0,dpr,0,0);foregroundPaint.paint(ctx);ctx.restore();}
   renderDiagnostics.count('observer_foreground_draws');
  }else if(state.vision.hideOutsideVision&&visionMask.overlay){
   const foreground=pose&&state.tokens[pose.id]||state.tokens[gm?selected:state.activeTokenId],at=foreground&&(visuals.get(foreground.id)||foreground);
   if(foreground&&canMove(foreground)&&foreground.floorId===currentFloorID&&pointInRenderBounds(state,currentFloorID,at.x,at.y)&&renderDiagnostics.predictionEnabled()&&!visionContains(displayVision,currentFloorID,at.x,at.y)){
    const reaction=emotes?.get(foreground.id);
    const display={...foreground,x:at.x,y:at.y,size:foreground.size*(reaction?5.2:1)};
    visionMask.drawForeground(camera,viewport.w,viewport.h,dpr,display,g=>drawOwnedVisionToken(g,foreground,at,dpr,reaction));
   }else visionMask.clearForeground();
  }
 }else {renderDiagnostics.setPredictionCoverage(null);visionMask.draw(ctx,null,camera,viewport.w,viewport.h,dpr);}
 const obstacleLines=!gm&&state?.obstacles?.floorId===currentFloorID?state.obstacles.lines:null;
 const clipWalls=obstacleLines?.length&&!wallVision&&state.floors?.[currentFloorID]?.renderBounds;
 if(clipWalls){ctx.save();clipFloorRenderBounds(ctx,state,state.floors[currentFloorID],renderBoundsPaths);}
 const wallStarted=obstacleLines?.length?performance.now():null;
 visibleWalls.draw(ctx,obstacleLines,wallVision,currentFloorID,camera,{right,bottom},visionMask.overlay,!gm,fog);
 if(wallStarted!==null)renderDiagnostics.sample('visible_walls_cpu_ms',performance.now()-wallStarted);
 if(clipWalls)ctx.restore();
 if(actionVisualGate.movement.size)actionVisualGate.advanceMovement(now,state?.tokens,visuals,confirmedCombatMoves,currentFloorID);
 const visibleHeadings=headingWedges?.filter(({id,history,x,y})=>{
  if(history)return visionContains(wallVision,currentFloorID,camera.x+x/camera.scale,camera.y+y/camera.scale);
  const at=visuals.get(id);
  return at&&visionContains(wallVision,currentFloorID,at.x,at.y)&&(gm||pointInRenderBounds(state,currentFloorID,at.x,at.y));
 });
 tokenHeadingOverlay.draw(ctx,visionMask.overlay,visibleHeadings,dpr);
 if(state?.vision&&!visionVisual.memoryDisabled){
  if(visionMemory.frame())dirty=true;
  visionMemory.draw(ctx,camera,viewport.w,viewport.h,dpr,state.tokens,sight,paint.accent);
 }
 if(state){const floor=state.floors?.[currentFloorID],resourceVisible=!gm&&floor?.renderBounds?(x,y,radius)=>renderBoundsResources.intersectsCircle(state,floor,x,y,radius):null;
  actionImpacts.drawForeground({ctx,camera,viewport,dpr,tokens:state.tokens,visuals,floorId:currentFloorID,resourceVisible,visible:p=>visionContains(wallVision,currentFloorID,p.x,p.y),now},visionMask.overlay);
 }else actionImpacts.clearForeground();
 if(state)actionProgressPanel.rollHUD.drawMap(ctx,state.tokens,visuals,currentFloorID,guidePointVisible);
 const activeFloor=state?.floors?.[currentFloorID];
 const feather=activeFloor?.renderBounds?sceneTree.renderFeather(activeFloor):0;
 if(feather)boundaryFeather.draw(ctx,renderBoundsPaths.path(state,activeFloor),feather,camera,viewport,MAP_BACKGROUND);
 else if(boundaryFeather.mask)boundaryFeather.clear();
 if(gm)drawPresetDropTarget();
 if(gm&&bestiary.opened)bestiary.work?.paint?.draw(ctx);
 if(mapFrame){const {start:a,current:b}=mapFrame;ctx.save();ctx.lineWidth=1/camera.scale;ctx.fillStyle='#edb67629';ctx.strokeStyle='#edb676';ctx.fillRect(a.x,a.y,b.x-a.x,b.y-a.y);ctx.strokeRect(a.x,a.y,b.x-a.x,b.y-a.y);ctx.restore();}
 const guideStarted=performance.now();drawPreparedZones();drawSpatialGuide(previewConeDrawn);renderDiagnostics.sample('spatial_guides_cpu_ms',performance.now()-guideStarted);
 if(gm){const token=mapTools.scaleOpen()?state.tokens?.[selected]:null,visual=token&&visuals.get(token.id);drawDimensionGuides(ctx,camera,state,currentFloorID,token&&visual?{...token,x:visual.x,y:visual.y}:token,state.elements?.[selectedElement]);npcManager.draw(ctx);}
 if(gm){obstacleEditor.draw(ctx,{left:camera.x,top:camera.y,right,bottom});areaEditor.draw(ctx);drawTransitionOverlay(ctx,state,currentFloorID,camera,{selectedId:selectedTransition,selectedKey:selectedTransitionKey,draft:transitionDraft,cursor:transitionCursor,drag:drag?.type?.startsWith('transition')?drag:null});}else {drawPlayerWalkableOverlay(ctx,state,currentFloorID,camera);drawPlayerTransitionMarkers(ctx,state?.transitionMarkers,currentFloorID,camera);}dirty=tokenAnimating||actionImpacts.active||areaBursts.active||dirty;
 ctx.restore();renderActiveTurnArrow(gm);
 if(portraitStats.deferred){
  dirty=true;
  renderDiagnostics.count('token_portraits_deferred',portraitStats.deferred);
 }
 if(portraitStats.rendered){
  renderDiagnostics.count('token_portraits_rendered',portraitStats.rendered);
  renderDiagnostics.sample('token_portraits_cpu_ms',portraitStats.ms);
 }
 if(state&&objectPointer&&!drag&&(objectPresentation.alt||objectMaskRevision!==objectMasks.revision)){
  const rect=canvas.getBoundingClientRect(),x=camera.x+(objectPointer.x-rect.left)/camera.scale,y=camera.y+(objectPointer.y-rect.top)/camera.scale,alt=objectPresentation.alt;
  const effect=alt?tokenEffectHoverAt(x,y):null;
  const hoveredEffect=objectPresentation.last?.element?.tokenEffects?objectPresentation.hovered:null;
  if((effect?.id||null)!==hoveredEffect||objectMaskRevision!==objectMasks.revision)updatePresentationPointer(x,y,objectPointer.x,objectPointer.y,alt,effect);
 }
 const imagesStarted=performance.now();scheduleImages();renderDiagnostics.sample('image_schedule_cpu_ms',performance.now()-imagesStarted);const zoomText=`${Math.round(camera.scale*100)}%`;if($('zoom').textContent!==zoomText)$('zoom').textContent=zoomText;
}
const mapTools=new MapToolsRuntime({dock:$('stage').querySelector('.quick-dice-dock'),board:canvas,combatSettingsMount:combatSettingsView,tokenEffectControl:createTokenEffectControl(),
 combatNavigation:{
  useOption:useTurnOption,
  avatar:loadDefinitionAvatar,
  openBattle:sceneId=>{
   const show=()=>{
    if(!isEditorView()||state.scene?.id!==sceneId||!state.initiative?.inCombat)return;
    sceneUI.show('combat');
    if(waitingForCombatants(state.initiative))mapTools.combatTracker.pick(true);
   };
   if(confirmLeaveEdit(show))show();
  },
  openSettings:(page,target)=>settingsCenter.open(page,target),focusActor:focusCombatActor,
  undoTurn:()=>$('combatHistory').querySelector('[data-direction="undo"]').click()
 },getState:()=>state,getCamera:()=>camera,getFloor:()=>currentFloorID,getSelected:()=>navigationToken(selected),isGM:isEditorView,editAreaDefinition:(id,manualDefaults)=>openMechanicEditor('effect',id,{manualDefaults}),editAreaAction:id=>openMechanicEditor('action',id),send,queue:queueCommand,toast,changed:()=>{dirty=true;},resetGridPreference:()=>{grid=null;},beforeActivate:()=>{if(!state||previewSwitchPending||drag||obstacleEditor.nodeDrag||actionTargetPicker.request)return false;obstacleEditor.deactivate();if(transitionDraft)cancelTransitionDraft();if(walkableTool)setWalkableTool('');if(renderBoundsTool)setRenderBoundsTool('');if(assetAreaTool)setAssetAreaTool(false);objectPresentation.hideHover();hideAreaInspection();return true;}});
actionProgressPanel.preparedHost=mapTools.combatHUD.prepared;

const controlHint=document.createElement('div');controlHint.className='token-control-hints';controlHint.hidden=true;mapTools.root.querySelector('.map-tools-strip').append(controlHint);
let controlHintKey='';
const spatialGuide=new SpatialGuide($('stage'),(id,signal)=>fetchSheetThumbnail(id,signal,true),()=>{dirty=true;});
function updateTokenControlUI(){
 const t=controlledToken(),g=drag?.type==='token'?drag:null,v=state?.initiative,rpg=!!t&&rpgContext===controlContext(t)&&!v?.inCombat,visible=!!t&&tokenInputAvailable(),preview=g?.combat&&g.moved?g.movementStatus:null;
 controlHint.hidden=!visible;mapTools.combatHUD.setMovementPreview(preview&&g.id===v?.active?{id:g.combat.resource,cost:preview.cost,allowed:preview.allowed}:null);
 if(!visible){controlHintKey='';return;}
 const h=controlHints({combat:!!v?.inCombat,paid:paidTurn(state),cone:canTurnLook(t),rpg,following:followLook,camera:followCamera&&!rpgView?.paused,gesture:g?.input,pending:!!outbox?.data.queue.some(c=>c.type==='combatMove')||confirmedCombatMoves.has(t.id),invalid:g?.input==='look'&&!!preview?.reason});
 const key=JSON.stringify(h);if(key===controlHintKey)return;controlHintKey=key;controlHint.dataset.tone=h.tone;
 const title=document.createElement('strong');title.textContent=h.label;const items=h.keys.map(([key,label,enabled])=>{const item=document.createElement('span');item.className='token-control-key';if(enabled!==undefined)item.dataset.enabled=String(enabled);const k=document.createElement('kbd');k.textContent=key;const text=document.createElement('span');text.textContent=label;item.append(k,text);return item;});
 const help=document.createElement('button');help.type='button';help.className='token-control-help';help.textContent='?';help.title='Справка и управление';help.setAttribute('aria-label',help.title);help.onclick=()=>helpDialog.showModal();controlHint.replaceChildren(title,...items,help);controlHint.title=[h.label,...h.keys.map(([k,v])=>`${k}: ${v}`)].join(' · ');
}

const obstacleEditor=new ObstacleEditor({
 mount:$('obstaclesMount'),getState:()=>state,getFloor:()=>currentFloorID,getCamera:()=>camera,
 obstacleSettingsPending:()=>outbox?.data.queue.some(cmd=>cmd.type==='setObstacleSettings'&&cmd.sceneId===state?.scene?.id),
 onDeactivate:()=>{if(sceneUI?.current==='obstacles'&&geometryMode==='walls')sceneUI.close();},
 allowed:()=>isEditorView()&&!previewSwitchPending,queue:queueCommand,changed:()=>{dirty=true;refreshEditorHistory();},toast,
 focus:tool=>{if(tool&&mapTools.hand)mapTools.activate('cursor');else canvas.focus();},
 savePreset:body=>presetAPI('/api/definitions/obstacle-preset',body),
 activate:()=>{
  mapTools.deactivate();
  if(walkableTool)setWalkableTool('');
  if(renderBoundsTool)setRenderBoundsTool('');
  if(transitionDraft)cancelTransitionDraft();
  if(assetAreaTool)setAssetAreaTool(false);
  objectPresentation.hideHover();hideAreaInspection();
  return true;
 }
});
refreshCombatHistory=installCombatHistory({
 state:()=>state,allowed:isEditorView,queue:queueCommand,toast,
 busy:()=>!!(outbox?.data.queue.length||positionOutbox?.data.queue.length||drag||previewSwitchPending)
});
refreshEditorHistory=installEditorHistory({
 state:()=>state,allowed:isEditorView,queue:queueCommand,toast,walls:obstacleEditor,areas:areaEditor,
 busy:()=>!!(outbox?.data.queue.length||positionOutbox?.data.queue.length||drag||mediaLibrary.busy||mapTools.drawing||areaEditor.gesture)
});
function toggleObstacleOverlay(key,id){if(!isEditorView())return;obstacleEditor[key]=!obstacleEditor[key];const b=$(id);b.classList.toggle('active',obstacleEditor[key]);b.setAttribute('aria-pressed',String(obstacleEditor[key]));dirty=true;}
function syncObstacleDirectionButton(){const b=$('showGMObstacleDirections'),all=obstacleEditor.directionMode==='all';b.classList.toggle('active',!!obstacleEditor.showDirections);b.setAttribute('aria-pressed',String(!!obstacleEditor.showDirections));b.title=`Пропуск: ${all?'все значки':'асимметрия и мини-плашки'} (J — сменить режим)`;}
function cycleObstacleDirections(){if(!isEditorView())return;obstacleEditor.cycleDirections();syncObstacleDirectionButton();}
function handleObstacleOverlayKey(e){if(!isEditorView()||e.ctrlKey||e.metaKey||e.altKey||document.querySelector('dialog[open]')||!['KeyG','KeyJ'].includes(e.code))return false;e.preventDefault();if(!e.repeat){if(e.code==='KeyG')toggleObstacleOverlay('showWalls','showGMObstacles');else cycleObstacleDirections();}return true;}
$('showGMObstacles').onclick=()=>toggleObstacleOverlay('showWalls','showGMObstacles');
$('showGMObstacleDirections').onclick=()=>{if(obstacleEditor.active)cycleObstacleDirections();else{toggleObstacleOverlay('showDirections','showGMObstacleDirections');obstacleEditor.clearMarkerHover();syncObstacleDirectionButton();}};
// Temporary GM-only wall marker size control; local to this tab.
const wallMarkerSizeDebug=document.createElement('label');wallMarkerSizeDebug.className='gm wall-marker-size-debug';wallMarkerSizeDebug.hidden=true;wallMarkerSizeDebug.title='Размер индикаторов стен (отладка)';
wallMarkerSizeDebug.innerHTML='Иконки <input type="range" min="50" max="200" step="5" value="100" aria-label="Размер индикаторов стен"><span>100%</span>';
const wallMarkerSizeRange=wallMarkerSizeDebug.querySelector('input'),wallMarkerSizeValue=wallMarkerSizeDebug.querySelector('span');
wallMarkerSizeRange.oninput=()=>{obstacleEditor.debugMarkerScale=wallMarkerSizeRange.valueAsNumber/100;wallMarkerSizeValue.textContent=wallMarkerSizeRange.value+'%';dirty=true;};
$('showGMObstacleDirections').after(wallMarkerSizeDebug);
for(const id of ['mediaLibraryToggle','objectPresetsToggle','bestiaryToggle'])$(id).addEventListener('click',()=>obstacleEditor.deactivate(),true);
const visionMount=document.createElement('section');visionMount.className='vision-dock';visionMount.hidden=true;visionMount.setAttribute('aria-label','Поле зрения');$('stage').append(visionMount);
visionControls=new VisionControls({mount:visionMount,mode:sendVisionMode,avatar:loadDefinitionAvatar,choose:(id,focus)=>{
 if(state?.playerPreview){choosePreviewToken(id,!!id);return;}
 activatePlayerToken(navigationToken(id),focus);
}});
function restoreWorkspacePanel(name,saved){
 if(!state||previewSwitchPending)return;
 if(saved&&isEditorView()){
  if(name==='sheet'&&navigationToken(saved.token)){select(saved.token);return;}
  if(name==='properties'){
   if(saved.element&&canSelectAsset(saved.element)){selectElement(saved.element,null,true);return;}
   if(saved.transition&&state.transitions?.[saved.transition]){selectTransition(saved.transition,saved.key);return;}
  }
 }
 if(name==='sheet'){
  if(presetSheetState||directSheetID||sheetAvailable(navigationToken(selected),isEditorView(),state.you.id,state.playerPreview,state.activeTokenId)){
   showBestiarySheet(false);return;
  }
  returnToBestiarySheet();return;
 }
 if(name==='properties'){
  if(isEditorView()&&(selectedElement||hasTransitionSelection())){sceneUI.show(name);return;}
  name=sceneUI.history.previous;
 }
 if(!isEditorView()&&!['actors','members','combat'].includes(name))name='actors';
 if(name==='npc'&&npcManager.opened){npcManager.report.setCompact(false);return;}
 if(sceneUI.current!==name)sceneUI.buttons[name]?.click();
}
function leaveWorkspacePanel(name,next){
 mapFrame=framedTokens=toolPointer=null;dirty=true;
 if(drag?.type==='tokenGroup'||drag?.type==='transitionPlace')drag=null;
 if(drag?.type==='pan')drag.onClick=null;
 if(name==='obstacles'){
  pendingGeometry=null;
  if(obstacleEditor.active)obstacleEditor.deactivate();
  sceneTree.lastBoundaryHelp='';
  if(walkableTool||renderBoundsTool)setRenderBoundsTool('');
  if(wallEditorScene){
   queueCommand('npcBehavior',{sceneId:wallEditorScene,npcEdit:{operation:'wallEditor',value:false,editorSession:state?.wallEditorSession},previewRevision:state?.previewRevision||0});
   wallEditorScene='';
  }
 }
 if(name==='transitions'&&transitionsOpen)setTransitionsOpen(false);
 if(name==='bestiary')closeBestiary();
 if(name==='presets')closeObjectPresets();
 if(name==='media'&&!mediaLibrary.picker)mediaLibrary.closePanel();
 if(name==='npc'&&npcManager.opened)npcManager.close();
 if(name==='combat'){mapTools.combatTracker.pick(false);mapTools.tracker.hidden=true;}
 if(name==='areas')mapTools.areaPanel.hidden=true;
 if(!next&&$('sceneDock').contains(document.activeElement))canvas.focus({preventScroll:true});
}
function changeWorkspaceTools(){
 // A shared panel can remain open while the workspace changes role.
 if(bestiary?.opened)queueMicrotask(()=>{
  if(!bestiary.opened||bestiary.tab!=='scene')return;
  if(bestiary.loaded)bestiary.explorer.render();
  bestiary.updateLayerContext();
 });
 if(selectedTransition)selectTransition('');
 else if(selectedElement||selectedAssets.size)selectElement(null);
 if(transitionDraft)cancelTransitionDraft();
 if(assetAreaTool)setAssetAreaTool(false);
 if(walkableTool||renderBoundsTool)setRenderBoundsTool('');
 mapTools.deactivate();mapTools.refreshUI();actionTargetPicker.close();
}
function actionShortcutContext(){
 if(!state?.scene)return null;
 if(presetSheetState){
  const snapshot=presetSheetState.data.sheet,draft=characterEditSession?.presetBase?characterEditSession:null;
  return {key:'preset:'+snapshot.characterId,snapshot,template:true,overrides:draft?.hotkeys||snapshot.preset?.hotkeys,
   canAssign:isEditorView()&&!!snapshot.permissions?.manage&&!draft?.saving&&!draft?.conflict};
 }
 const token=navigationToken(isEditorView()?selected:state.activeTokenId||selected);
 const id=directSheetID||(state.playerPreview?state.activeCharacterId:token?.characterInstanceId);
 if(!id)return null;
 const watched=characterWatch.snapshot,snapshot=watched?.characterId===id?watched:null;
 return {key:'character:'+id,id,snapshot,defaults:snapshot?.defaultHotkeys,overrides:snapshot?.instance?.hotkeys,
  canAssign:!!snapshot?.permissions?.edit&&!state.playerPreview&&!previewSwitchPending&&!pendingActiveSwitch};
}
function setActionShortcut(context,slot,choice,inherit){
 if(context.template){
  if(!characterEditSession?.presetBase)openCharacterEdit();
  const draft=characterEditSession;
  if(!draft?.presetBase||draft.characterId!==context.snapshot.characterId||draft.saving||draft.conflict)return;
  if(choice)draft.hotkeys[slot]=choice;else delete draft.hotkeys[slot];
  workspaceMenus.syncShortcuts();updateEditButtons();
  return;
 }
 queueCommand('characterHotkeySet',{characterId:context.id,characterHotkey:{slot,...choice,inherit}});
}
function runActionShortcut(context,choice,popup,close){
 if(pendingActiveSwitch||previewSwitchPending){toast('Дождитесь переключения персонажа');return;}
 const snapshot=context.snapshot;
 const actor=snapshot&&actionActorToken(snapshot);
 if(context.template||directSheetID||!actor){toast('Выберите персонажа на сцене');return;}
 if(sheetEdit){toast('Завершите редактирование персонажа');return;}
 if(choice.objectId){
  const source=currentStackAction(snapshot,choice);
  if(!source){
   toast(itemStacks(snapshot).byObject.has(choice.objectId)?'Сначала экипируйте предмет':'Предметы закончились');
   return;
  }
  choice=source;
 }
 const matches=option=>option.actionId===choice.actionId&&(option.sourceId||'')===(choice.sourceId||'');
 const available=snapshot.effective?.actionSources?.some(matches);
 const item=choice.sourceId?snapshot.instance?.inventory?.find(entry=>entry.id===choice.sourceId):null;
 if(!available){
  toast(item&&!item.equipped?'Сначала экипируйте предмет':'Действие или его источник недоступны');
  return;
 }
 const card=renderActionChoiceCard(snapshot,choice,item,false,true);
 const trigger=card.actionTrigger,chooser=card.actionModeChooser;
 popup.hidden=!chooser;popup.replaceChildren(card);
 actionProgressPanel.render();
 if(chooser&&!trigger.disabled&&!trigger.hasAttribute('aria-disabled')){
  card.addEventListener('click',event=>{
   const mode=event.target.closest('button[data-mode-id]');
   if(mode&&!mode.disabled&&!mode.hasAttribute('aria-disabled'))close();
  });
  trigger.click();
  if(!chooser.hidden)return;
 }else trigger.click();
 close();
}
function installSceneWorkspace(){
 $('dockTitle').after(floorGrid.root);
 $('recentCharacter').onclick=returnToBestiarySheet;
const body=$('dockBody'),media=$('mediaLibraryMount'),sidebar=$('sidebarFrame');
 const buttons={actors:$('objectsTab'),members:$('campaignMembers'),obstacles:$('obstaclesTab'),transitions:$('transitionsTab'),media:$('mediaLibraryToggle'),bestiary:bestiaryToggle,presets:objectPresetsToggle,npc:npcManager.toggle,combat:mapTools.initiativeButton,areas:mapTools.areasButton,sheet:$('recentCharacter')};
 buttons.combat.append(document.createTextNode('Бой'));
 buttons.combat.setAttribute('aria-label','Бой');
 $('sceneTabs').append(buttons.combat,buttons.npc);
 $('dockTitle').after(mapTools.combatTracker.round);
 body.append(mapTools.tracker,mapTools.areaPanel,npcManager.panel);
 sceneUI=new SceneWorkspace({
  onPanel:name=>mapTools.restorePointer(name),
  buttons,frames:{actors:sidebar,members:sidebar,obstacles:sidebar,sheet:inspectorFrame,properties:inspectorFrame,transitions:inspectorFrame,bestiary:inspectorFrame,presets:inspectorFrame,media,combat:mapTools.tracker,areas:mapTools.areaPanel,npc:npcManager.panel},
  getSelection:()=>({token:selected,element:selectedElement,transition:selectedTransition,key:selectedTransitionKey}),
  canSwitch:confirmLeaveEdit,leave:leaveWorkspacePanel,switchTools:changeWorkspaceTools,restore:restoreWorkspacePanel,setup:page=>workspaceMenus.setup(page)
 });
 // These controls can also open from map gestures, NPC commands, the HUD and keyboard.
 // Observe only the panel's own hidden flag, never its frequently updated contents.
 for(const name of ['combat','npc','media','areas']){
  const panel=sceneUI.frames[name];
  new MutationObserver(()=>{
   if(!state||name==='media'&&mediaLibrary.picker)return;
   if(!panel.hidden){
    if(name==='combat'||isEditorView())sceneUI.show(name);
   }else if(sceneUI.current===name&&!(name==='npc'&&npcManager.opened))sceneUI.close();
  }).observe(panel,{attributes:true,attributeFilter:['hidden']});
 }
 sceneUI.render();
 workspaceMenus=installWorkspaceMenus({
  ui:sceneUI,tools:mapTools,visionMount,settings:settingsCenter,
  isGM:isEditorView,getState:()=>state,selectedToken:()=>navigationToken(selected),
  actors:()=>state?.playerPreview&&state.previewTokenChoices?[...state.previewTokenChoices.values()]:
   Object.values(isEditorView()?state?.tokenCatalog||state?.tokens||{}:state?.ownedTokens||{}),
  pick:id=>state?.playerPreview?choosePreviewToken(id,true):focusListedToken(id),home:goCampaignHome,
  emoteToken,sendEmote,soundEnabled:()=>emoteSound,toggleEmoteSound,
  hotkeys:{context:actionShortcutContext,assign:setActionShortcut,activate:runActionShortcut}
 });
 headerMenus.push(workspaceMenus.vision);
 workspaceMenus.vision.addEventListener('click',event=>{
  if(event.target.closest('summary'))for(const menu of headerMenus)if(menu!==workspaceMenus.vision)menu.open=false;
 });
}
settingsCenter=new SettingsCenter({
 tools:mapTools,definitions:definitionsEditor,editor:resourceOverlayEditor,resources:resourceEditorMount,
 combat:combatSettingsView,dice,queue:queueCommand,request:presetAPI,saveVisual,saveGlow,
 visual:()=>visionVisual,state:()=>state,campaign:()=>campaign,overlayState:resourceOverlayState,
 allowed:()=>isGM(state?.you||campaign?.you)&&!state?.playerPreview,grid:()=>grid,redraw:()=>{dirty=true;},
 effectMode:()=>tokenEffectMode,setEffectMode:value=>{const control=tokenEffectSelects[0];control.value=value;control.dispatchEvent(new Event('change',{bubbles:true}));},
 openNPC:()=>restoreWorkspacePanel('npc'),home:goCampaignHome
});
installSceneWorkspace();
const diagnosticMount=document.createElement('section');diagnosticMount.className='render-diag-mount';diagnosticMount.setAttribute('aria-label','Диагностика отрисовки и сети');const diagnosticSettings=document.createElement('div');diagnosticSettings.className='vision-diagnostics-settings';
const inspectorDiagnostics=document.querySelector('.inspector-diagnostics');
diagnosticSettings.append(diagnosticMount,inspectorDiagnostics,$('technicalLogToggle'));visionDiagnosticsView.append(diagnosticSettings);
// The campaign settings are GM-only. Players and Player View retain access
// to the same local diagnostic instance through the profile settings menu.
const visionDiagnosticsDialog=document.createElement('dialog');visionDiagnosticsDialog.className='account-dialog vision-diagnostics-dialog';visionDiagnosticsDialog.setAttribute('aria-label','Диагностика FOV');
visionDiagnosticsDialog.innerHTML='<h2>Диагностика FOV</h2><form method="dialog"><button type="submit">Закрыть</button></form>';document.body.append(visionDiagnosticsDialog);
$('profileVisionDiagnostics').onclick=()=>{npcRecording.place();visionDiagnosticsDialog.insertBefore(diagnosticSettings,visionDiagnosticsDialog.querySelector('form'));visionDiagnosticsDialog.showModal();};
visionDiagnosticsDialog.addEventListener('close',()=>{
 visionDiagnosticsView.append(diagnosticSettings);
 if(npcManager.report.visible)npcRecording.place(npcManager.report.controls);
});
const workspaceActive=()=>!document.hidden&&!$('app').hidden&&!$('workspace').hidden;
const renderDiagnostics=new RenderDiagnostics({mount:diagnosticMount,send,canCompareMask:()=>!!state&&isGM(state.you)&&!previewSwitchPending,changed:()=>{dirty=true;},context:()=>({
 active:workspaceActive(),connected:socket?.readyState===WebSocket.OPEN,role:state?isEditorView()?'gm':state.playerPreview?'preview':'player':null,vision_mode:state?.vision?.mode??null,
 canvas:[canvas.width,canvas.height],viewport:[viewport.w,viewport.h],zoom:camera.scale,continuous:$('continuous').checked,
 drag:drag?.type??null,combat_drag:!!drag?.combat,tokens:tokenIndex.size??Object.keys(state?.tokens||{}).length,elements:Object.keys(state?.elements||{}).length,
 vision_visual:visionVisual,prediction_geometry_public:!!state?.vision?.predictionGeometryPublic,prediction_geometry_edges:state?.vision?.predictionGeometry?.edges?.length||0,mask_opaque:!!state?.vision?.hideOutsideVision,mask_raster:visionMask.canvas?[visionMask.canvas.width,visionMask.canvas.height]:null,
 masks:state?.vision?.masks?.length||0,vertices:(state?.vision?.masks||[]).reduce((n,p)=>n+(p?.length||0),0),areas:state?.areas?.length||0,
 image_ram_mib:Math.round((memoryBytes+artwork.bytes)/MIB*10)/10,token_portrait_ram_mib:Math.round(portraitStats.bytes/MIB*10)/10,active_image_loads:activeLoads,ws_buffered_bytes:socket?.bufferedAmount||0
})});
const npcDiagnosticMount=document.createElement('section');
npcDiagnosticMount.className='render-diag-mount gm';
npcDiagnosticMount.hidden=true;
diagnosticSettings.prepend(npcDiagnosticMount);
const npcRecording=new NPCRecording({mount:npcDiagnosticMount,monitor:npcManager.report,send,scene:()=>state?.scene?.id,fov:renderDiagnostics,toast});
settingsCenter.attachRecorder(renderDiagnostics,npcRecording,journal);
settingsCenter.recorder.bindConnection($('connection'),()=>isEditorView()&&!!state.scene?.id&&socket?.readyState===WebSocket.OPEN,toast);
function loop(now){
 if(sceneResizePending)resize();
 if(transitionFollow)applyTransitionFollow();
 const active=workspaceActive(),started=performance.now();renderDiagnostics.frame(now,active);processMapPan();const toolsStarted=performance.now();mapTools.tick(now);if(active)renderDiagnostics.sample('map_tools_cpu_ms',performance.now()-toolsStarted);const dragStarted=performance.now();tickTokenControls(now,active);if(active&&drag?.type==='token')renderDiagnostics.sample('token_drag_cpu_ms',performance.now()-dragStarted);
 const cameraMoved=renderDiagnostics.cameraFrame(now,active,camera,viewport);
 if(active&&(visionPredictor.needsFrame(now)||visionMask.needsFrame(now)||fogOfWar.needsFrame(now)||now>=regionShrinkAt))dirty=true;
 if(active&&now>=npcPlayback.nextFrameAt)dirty=true;
 if(active&&npcPlayback.activeCount)npcPlayback.clock.ping(now,send);
 if(active&&confirmedCombatMoves.size)renderDiagnostics.count('combat_move_animation_frames');
 if(active&&entityReveals.tick(now)){dirty=true;renderDiagnostics.count('entity_reveal_frames');}
 if(!$('app').hidden&&(dirty||$('continuous').checked)){updateTokenControlUI();const drawStarted=performance.now();draw(now);if(active)renderDiagnostics.draw(now,performance.now()-drawStarted,cameraMoved);}
 if(active&&cursorCoordinates.enabled)cursorCoordinates.frame(camera,viewport);
 if(npcManager.report.active)npcManager.report.frame(now,active,performance.now()-started);
 if(active){renderDiagnostics.sample('loop_cpu_ms',performance.now()-started);if(drag?.type)renderDiagnostics.count('drag_'+drag.type);if(drag?.combat)renderDiagnostics.count('combat_drag_frames');}
 lastFrame=now;requestAnimationFrame(loop);
}requestAnimationFrame(loop);
document.addEventListener('visibilitychange',()=>{renderDiagnostics.lastRaf=null;renderDiagnostics.lastDraw=null;renderDiagnostics.lastCamera=null;renderDiagnostics.setPredictionCoverage(null);renderDiagnostics.event('visibility',{hidden:document.hidden});});
setInterval(()=>{renderDiagnostics.tick(workspaceActive());expireRemotePositions(visuals,performance.now());},1000);
setInterval(()=>{trimImages();if(failures.size)dirty=true;$('diagnostics').textContent=`RAM изображений ${((memoryBytes+artwork.bytes)/MIB).toFixed(1)} / ${memoryLimit/MIB} МБ${imageMemorySetting==='auto'?' · Auto':''}\nДиск ${(diskBytes/MIB).toFixed(1)} / ${DISK_LIMIT/MIB} МБ${diskEnabled?'':' · недоступен'} · R/W ${diskReads}/${diskWrites} · evict ${diskEvictions} · drop ${diskDrops}\nТайлы ↓ ${(tileBytes/MIB).toFixed(2)} МБ · кэш ${cacheHits} · LOD fallback ${lodFallbacks}\nDecode ${decodeCount} · ${decodeMs.toFixed(0)} мс суммарно · edge ${decodeEdge} · degrade ${imageDegradations}\nWS ↓ ${(bytesIn/1024).toFixed(1)} ↑ ${(bytesOut/1024).toFixed(1)} КБ\nЗагрузка ${activeLoads} · ошибки ${failures.size}`;},1000);

// Browser automation waits for the entire module to finish, not merely the HTML.
document.documentElement.dataset.atlasReady='true';
