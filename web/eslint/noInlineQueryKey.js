// Query keys come from `keys` in src/lib/queries.ts (README, "Data and feedback"), so that every
// invalidation names the same key as the query it refreshes. This rule reports a key written as an
// array where a query, a filter or get/setQueryData takes it, also through a variable declared with
// that array in the same file (`const key = ['service', id]`). It does not follow an argument,
// whose key is checked where the caller writes it, nor an import from another module.

const unwrap = (node) => {
  while (node && (node.type === 'TSAsExpression' || node.type === 'TSSatisfiesExpression')) node = node.expression
  return node
}

function declaredValue(scope, name) {
  for (let s = scope; s; s = s.upper) {
    const variable = s.set.get(name)
    if (variable) {
      const def = variable.defs[0]
      return def?.type === 'Variable' ? def.node.init : null
    }
  }
  return null
}

/** @type {import('eslint').Rule.RuleModule} */
export const noInlineQueryKey = {
  meta: {
    type: 'problem',
    docs: { description: 'Take query keys from `keys` in src/lib/queries.ts' },
    messages: { inline: 'Take this query key from `keys` in src/lib/queries.ts.' },
    schema: [],
  },
  create(context) {
    const check = (value) => {
      const node = unwrap(value)
      const written = node?.type === 'Identifier' ? unwrap(declaredValue(context.sourceCode.getScope(node), node.name)) : node
      if (written?.type === 'ArrayExpression') context.report({ node: value, messageId: 'inline' })
    }
    return {
      'ObjectExpression > Property[key.name="queryKey"]': (node) => check(node.value),
      'CallExpression[callee.property.name=/^(get|set)QueryData$/]': (node) => check(node.arguments[0]),
    }
  },
}
