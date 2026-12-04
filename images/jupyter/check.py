"""The solvers of the course solve in Jupyter's Python, or the build fails
here and not in a student's notebook (plan of step 6, part 6f): a small
integer program (max 5x + 4y, 6x + 4y <= 24, x + 2y <= 6, optimum 20) with
HiGHS, PuLP and Pyomo, and a small nonlinear one (min (x - 2)^2 + 1,
optimum 1) with Ipopt, through Pyomo and through cyipopt."""

import highspy
import psycopg  # noqa: F401
import pulp
import pyomo.environ as pyo
import cyipopt
import numpy as np


def check(name, value, want):
    print(f"{name}: {value}")
    if abs(value - want) > 1e-6:
        raise SystemExit(f"{name} solved to {value}, want {want}")


h = highspy.Highs()
h.setOptionValue("output_flag", False)
x = h.addIntegral(lb=0, ub=10)
y = h.addIntegral(lb=0, ub=10)
h.addConstr(6 * x + 4 * y <= 24)
h.addConstr(x + 2 * y <= 6)
h.maximize(5 * x + 4 * y)
check("highspy", h.getInfo().objective_function_value, 20)

p = pulp.LpProblem("milp", pulp.LpMaximize)
px = p.add_variable("x", lowBound=0, upBound=10, cat="Integer")
py = p.add_variable("y", lowBound=0, upBound=10, cat="Integer")
p += 5 * px + 4 * py
p += 6 * px + 4 * py <= 24
p += px + 2 * py <= 6
p.solve(pulp.HiGHS(msg=False))
check("pulp", pulp.value(p.objective), 20)

m = pyo.ConcreteModel()
m.x = pyo.Var(domain=pyo.NonNegativeIntegers, bounds=(0, 10))
m.y = pyo.Var(domain=pyo.NonNegativeIntegers, bounds=(0, 10))
m.profit = pyo.Objective(expr=5 * m.x + 4 * m.y, sense=pyo.maximize)
m.a = pyo.Constraint(expr=6 * m.x + 4 * m.y <= 24)
m.b = pyo.Constraint(expr=m.x + 2 * m.y <= 6)
pyo.SolverFactory("appsi_highs").solve(m)
check("pyomo highs", pyo.value(m.profit), 20)

n = pyo.ConcreteModel()
n.x = pyo.Var(initialize=0.0)
n.cost = pyo.Objective(expr=(n.x - 2) ** 2 + 1)
pyo.SolverFactory("ipopt").solve(n)
check("pyomo ipopt", pyo.value(n.cost), 1)


class Problem:
    def objective(self, v):
        return (v[0] - 2) ** 2 + 1

    def gradient(self, v):
        return np.array([2 * (v[0] - 2)])


nlp = cyipopt.Problem(n=1, m=0, problem_obj=Problem(), lb=[-10.0], ub=[10.0])
nlp.add_option("print_level", 0)
_, info = nlp.solve(np.array([0.0]))
check("cyipopt", info["obj_val"], 1)
