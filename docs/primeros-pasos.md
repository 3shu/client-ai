# Primeros pasos

Los pasos 1 a 5 no crean código. El paso 6 empieza solo cuando apruebes el plan.

## 1. Comprobar las herramientas

```bash
go version
git --version
claude --version
```

La primera versión del código se preparó con Go 1.26. Si `go version` muestra una anterior, actualízala antes del paso 6.

## 2. Preparar la carpeta

Descomprime `client-ai-inicio.zip` y copia su contenido:

```bash
mkdir -p /Users/3shumac/Documents/apps/go/client-ai
cd /Users/3shumac/Documents/apps/go/client-ai
unzip -n ~/Downloads/client-ai-inicio.zip
ls
git init
```

La opción `-n` evita sobrescribir archivos que ya existan. Debes ver `CLAUDE.md`, `context.md` y `docs/`.

## 3. Identificar las dos instancias

```bash
type claude
type claude-sdc
claude auth status
claude-sdc auth status
```

- `type claude-sdc` muestra si es un alias, una función o un script, y qué `CLAUDE_CONFIG_DIR` usa.
- Los dos `auth status` deben mostrar un `configDirectory` distinto y `loggedIn: true`.
- Si el directorio es el mismo, las instancias no están separadas. Resuélvelo antes de seguir.

Completa con eso la sección «Datos de esta Mac por completar» de `context.md`. No pegues tokens ni correos.

## 4. Comprobar que ambas leen el contexto

Desde la carpeta del proyecto, abre `claude`, ejecuta `/memory` y verifica que aparezca el `CLAUDE.md` del proyecto. Si pide permiso para importar `context.md`, acéptalo. Luego pregunta:

```
¿En qué fase está el proyecto y qué instancia corresponde a cada ámbito?
```

Cierra y repite con `claude-sdc`. Las dos deben responder lo mismo: planificación, `personal` con `claude` y trabajo con `claude-sdc`.

## 5. Pedir el plan de la semana 1

Abre la instancia que prefieras, entra en modo plan con `Shift+Tab` y pega:

```
Lee context.md y, en docs/especificacion.md, las secciones «Producto y alcance»,
«Arquitectura», «Orden de construcción» y «Criterios de aceptación». De
docs/politicas.md, lee el esquema YAML y los errores de validación.

Propón el plan de la semana 1 (Foundation y CLI), sin escribir código:
- paquetes e interfaces, con la responsabilidad de cada uno;
- tareas pequeñas, en orden, cada una con la forma de comprobarla;
- cómo se registran las dos instancias, claude y claude-sdc;
- pruebas que no toquen mis configuraciones reales;
- decisiones que necesitas de mí antes de empezar.
```

Revisa el plan y pide que lo guarde en `docs/plan-semana-1.md`.

## 6. Empezar a construir

1. Decide la ruta del módulo de Go, por ejemplo `github.com/<usuario>/client-ai`.
2. Decide si se reutiliza la primera versión del código o se empieza de cero.
3. Pide a Claude que cambie la sección «Fase actual» de `CLAUDE.md` a construcción de la semana 1.
4. Aprueba la primera tarea del plan. Lo recomendable es la configuración y el registro de proyectos, que son la base de los cuatro comandos.
